package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/store"
	v2 "github.com/otuschhoff/okuri/v2"
)

func TestArchiveAPI_ListDownloadAndVerify(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(tmp, "okuri.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if initErr := v2.InitSchema(ctx, h); initErr != nil {
		t.Fatalf("init schema: %v", initErr)
	}
	st := v2.NewStore(h)
	blobs, err := v2.NewBlobStore(filepath.Join(tmp, "blobs"), st)
	if err != nil {
		t.Fatalf("new blob store: %v", err)
	}

	pdfBytes := []byte("%PDF-1.4\n%archived-label\n%%EOF\n")
	stored, err := blobs.Put(ctx, "tracking", "1366852745", "carrier_label", "label-1366852745.pdf", pdfBytes)
	if err != nil {
		t.Fatalf("put blob: %v", err)
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	tok, _, err := sessions.Create(auth.Identity{
		Subject:  "admin-1",
		Username: "admin",
		Role:     auth.RoleAdmin,
		Provider: "spnego",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	cookie := &http.Cookie{
		Name:     "okuri_session",
		Value:    tok,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}

	srv := NewServer(Dependencies{
		Config:    config.Config{},
		V2Store:   st,
		BlobStore: blobs,
		Sessions:  sessions,
	})

	// 1. List blobs by entity
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/archive/blobs?entity_type=tracking&entity_id=1366852745", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list blobs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed []v2.VoucherBlob
	if uErr := json.Unmarshal(rec.Body.Bytes(), &listed); uErr != nil || len(listed) != 1 {
		t.Fatalf("unexpected blobs list: len=%d err=%v", len(listed), uErr)
	}

	// 2. Download verified PDF blob
	dlReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/archive/blobs/"+strconv.FormatInt(stored.ID, 10)+"/download", nil)
	dlReq.AddCookie(cookie)
	dlRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK {
		t.Fatalf("download blob status=%d body=%s", dlRec.Code, dlRec.Body.String())
	}
	if !bytes.Equal(dlRec.Body.Bytes(), pdfBytes) {
		t.Fatalf("downloaded bytes mismatch")
	}
	if got := dlRec.Header().Get("X-Content-SHA256"); got != stored.SHA256 {
		t.Fatalf("X-Content-SHA256=%q want=%q", got, stored.SHA256)
	}

	// 3. Admin verify endpoint
	vReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/archive/verify", nil)
	vReq.AddCookie(cookie)
	vRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(vRec, vReq)
	if vRec.Code != http.StatusOK {
		t.Fatalf("verify blobs status=%d body=%s", vRec.Code, vRec.Body.String())
	}
	var vRep v2.BlobVerifyReport
	if err := json.Unmarshal(vRec.Body.Bytes(), &vRep); err != nil || !vRep.Valid || vRep.Checked != 1 {
		t.Fatalf("unexpected verify report: %+v err=%v", vRep, err)
	}
}

func TestConsignmentPDF_StoreOnceAdminRegenerateAndDraftDynamic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	primary, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(tmp, "legacy.db")})
	if err != nil {
		t.Fatalf("open primary sqlite: %v", err)
	}
	defer func() { _ = primary.Close() }()
	if initErr := store.InitSQLiteSchema(ctx, primary); initErr != nil {
		t.Fatalf("init primary schema: %v", initErr)
	}
	_, err = primary.Writer().ExecContext(ctx, `
		INSERT INTO dConsignment (idConsignment, xidConsignment, sTableId, sCompany, nConsignmentNumber, dConsignmentDate, sState, sDestinationCountry, nDocuments, xRowVersion)
		VALUES
			(101, X'0102030405060708090a0b0c0d0e0f10', 'CONS', '318', 893, '2026-12-15', 'V', 'US', 1, X'0000000000000001'),
			(102, X'1102030405060708090a0b0c0d0e0f10', 'CONS', '318', 894, '2026-12-28', 'O', 'FR', 1, X'0000000000000002');
	`)
	if err != nil {
		t.Fatalf("seed primary: %v", err)
	}

	v2h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(tmp, "okuri.db")})
	if err != nil {
		t.Fatalf("open v2 sqlite: %v", err)
	}
	defer func() { _ = v2h.Close() }()
	if initErr := v2.InitSchema(ctx, v2h); initErr != nil {
		t.Fatalf("init v2 schema: %v", initErr)
	}
	_, err = v2h.Writer().ExecContext(ctx, `
		INSERT INTO consignments (id, legacy_guid, company_code, consignment_number, consignment_date, state, destination_country)
		VALUES
			(101, 'g101', '318', 893, '2026-12-15', 'V', 'US'),
			(102, 'g102', '318', 894, '2026-12-28', 'O', 'FR');
		INSERT INTO meta (key, value) VALUES ('last_projected_at', '2027-01-02T00:00:00Z');
	`)
	if err != nil {
		t.Fatalf("seed v2: %v", err)
	}
	st := v2.NewStore(v2h)
	blobs, err := v2.NewBlobStore(filepath.Join(tmp, "blobs"), st)
	if err != nil {
		t.Fatalf("new blob store: %v", err)
	}

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: time.Hour,
		MaxSessions: 10,
	})
	adminTok, adminID, err := sessions.Create(auth.Identity{Subject: "a1", Username: "admin", Role: auth.RoleAdmin, Provider: "spnego"})
	if err != nil {
		t.Fatalf("create admin session: %v", err)
	}
	viewerTok, _, err := sessions.Create(auth.Identity{Subject: "v1", Username: "viewer", Role: auth.RoleViewer, Provider: "spnego"})
	if err != nil {
		t.Fatalf("create viewer session: %v", err)
	}
	adminCookie := &http.Cookie{Name: "okuri_session", Value: adminTok, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	viewerCookie := &http.Cookie{Name: "okuri_session", Value: viewerTok, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}

	srv := NewServer(Dependencies{
		Config:    config.Config{Server: config.ServerConfig{ReadOnly: true}},
		DB:        primary,
		V2Store:   st,
		BlobStore: blobs,
		Sessions:  sessions,
	})

	// 1. First GET on finalized shipment #893 generates and freezes the PDF.
	req1 := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/consignments/101/pdf/delivery_note", nil)
	req1.AddCookie(viewerCookie)
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Header().Get("X-Document-Source") != "generated" || rec1.Header().Get("X-Content-SHA256") == "" {
		t.Fatalf("first finalized PDF: status=%d src=%q sha=%q body=%s", rec1.Code, rec1.Header().Get("X-Document-Source"), rec1.Header().Get("X-Content-SHA256"), rec1.Body.String())
	}

	// 2. Second GET serves stored copy without re-rendering.
	req2 := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/consignments/101/pdf/delivery_note", nil)
	req2.AddCookie(viewerCookie)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-Document-Source") != "stored" || rec2.Header().Get("X-Content-SHA256") != rec1.Header().Get("X-Content-SHA256") {
		t.Fatalf("second finalized PDF: status=%d src=%q sha=%q", rec2.Code, rec2.Header().Get("X-Document-Source"), rec2.Header().Get("X-Content-SHA256"))
	}

	// 3. Non-admin cannot regenerate.
	reqDenied := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/consignments/101/pdf/delivery_note?regenerate=1", nil)
	reqDenied.AddCookie(viewerCookie)
	recDenied := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDenied, reqDenied)
	if recDenied.Code != http.StatusForbidden {
		t.Fatalf("viewer regenerate status=%d want 403", recDenied.Code)
	}

	// 4. Admin can regenerate even while ReadOnly is enabled.
	reqRegen := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/consignments/101/pdf/delivery_note/regenerate", nil)
	reqRegen.AddCookie(adminCookie)
	reqRegen.Header.Set(auth.CSRFHeaderName, adminID.CSRFToken)
	recRegen := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRegen, reqRegen)
	if recRegen.Code != http.StatusOK {
		t.Fatalf("admin regenerate status=%d body=%s", recRegen.Code, recRegen.Body.String())
	}

	// 5. Draft Open shipment #894 renders dynamically without freezing.
	reqDraft := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/consignments/102/pdf/delivery_note", nil)
	reqDraft.AddCookie(viewerCookie)
	recDraft := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDraft, reqDraft)
	if recDraft.Code != http.StatusOK || recDraft.Header().Get("X-Document-Source") != "dynamic" {
		t.Fatalf("draft PDF: status=%d src=%q", recDraft.Code, recDraft.Header().Get("X-Document-Source"))
	}
}
