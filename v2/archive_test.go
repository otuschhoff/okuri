package v2

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
)

func TestBlobStoreReadAndVerifyAllBlobs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(tmp, "okuri.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = h.Close() }()
	if initErr := InitSchema(ctx, h); initErr != nil {
		t.Fatalf("init schema: %v", initErr)
	}

	st := NewStore(h)
	blobs, err := NewBlobStore(filepath.Join(tmp, "blobs"), st)
	if err != nil {
		t.Fatalf("new blob store: %v", err)
	}

	pdfBytes := []byte("%PDF-1.4\n%test-carrier-label\n%%EOF\n")
	blob, err := blobs.Put(ctx, "tracking", "1366852745", "carrier_label", "label.pdf", pdfBytes)
	if err != nil {
		t.Fatalf("put blob: %v", err)
	}
	if blob.ID <= 0 {
		t.Fatalf("expected persisted blob ID > 0, got %d", blob.ID)
	}

	got, err := blobs.Read(blob.RelPath, blob.SHA256)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	if !bytes.Equal(got, pdfBytes) {
		t.Fatalf("blob bytes mismatch")
	}

	rep, err := st.VerifyAllBlobs(ctx, blobs)
	if err != nil {
		t.Fatalf("verify all blobs: %v", err)
	}
	if !rep.Valid || rep.Checked != 1 || rep.UniqueFiles != 1 {
		t.Fatalf("unexpected verify report: %+v", rep)
	}

	// Simulate disk tampering and ensure Read and VerifyAllBlobs both detect it.
	absPath := filepath.Join(blobs.Root(), filepath.FromSlash(blob.RelPath))
	if chErr := os.Chmod(absPath, 0o600); chErr != nil {
		t.Fatalf("chmod: %v", chErr)
	}
	if wErr := os.WriteFile(absPath, []byte("tampered"), 0o600); wErr != nil {
		t.Fatalf("tamper write: %v", wErr)
	}
	if _, rErr := blobs.Read(blob.RelPath, blob.SHA256); !errors.Is(rErr, ErrBlobIntegrity) {
		t.Fatalf("expected ErrBlobIntegrity, got %v", rErr)
	}
	rep2, err := st.VerifyAllBlobs(ctx, blobs)
	if err != nil {
		t.Fatalf("verify all blobs after tamper: %v", err)
	}
	if rep2.Valid || len(rep2.Failures) != 1 {
		t.Fatalf("expected integrity failure report, got %+v", rep2)
	}
}

func TestArchiveHelpersDecodeAndGunzip(t *testing.T) {
	t.Parallel()

	rawPDF := []byte("%PDF-1.7\nhello world\n")
	b64 := base64.StdEncoding.EncodeToString(rawPDF)
	decoded, ok := decodeBase64Payload(" \r\n" + b64[:10] + "\n" + b64[10:] + "\r\n ")
	if !ok || !bytes.Equal(decoded, rawPDF) {
		t.Fatalf("base64 decode failed: ok=%v got=%q", ok, decoded)
	}

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	xmlPayload := []byte("<Manifest><Count>3</Count></Manifest>")
	if _, err := zw.Write(xmlPayload); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	plain, err := maybeGunzip(gz.Bytes(), true)
	if err != nil || !bytes.Equal(plain, xmlPayload) {
		t.Fatalf("gunzip failed: err=%v got=%q", err, plain)
	}
}
