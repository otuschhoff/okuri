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
