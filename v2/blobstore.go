package v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	blobDirPerm    = 0o750
	blobFilePerm   = 0o400
	defaultBlobExt = ".bin"
)

// VoucherBlob represents an immutable, content-addressed file stored outside SQLite.
// DisplayName, DocLabel, Carrier, and EventTime are computed read-time presentation fields.
type VoucherBlob struct {
	ID          int64  `json:"id"`
	SHA256      string `json:"sha256"`
	EntityType  string `json:"entity_type"`
	EntityID    string `json:"entity_id"`
	DocType     string `json:"doc_type"`
	FileName    string `json:"file_name"`
	RelPath     string `json:"rel_path"`
	SizeBytes   int64  `json:"size_bytes"`
	CreatedAt   string `json:"created_at"`
	DisplayName string `json:"display_name,omitempty"`
	DocLabel    string `json:"doc_label,omitempty"`
	Carrier     string `json:"carrier,omitempty"`
	EventTime   string `json:"event_time,omitempty"`
}

// BlobStore manages read-only, content-addressed WORM blobs on disk
// (<root>/<sha256[:2]>/<sha256><ext>) indexed in okuri.db's voucher_blobs table.
type BlobStore struct {
	root  string
	store *Store
}

// NewBlobStore initializes a filesystem WORM [BlobStore] rooted at rootDir.
func NewBlobStore(rootDir string, store *Store) (*BlobStore, error) {
	cleaned := filepath.Clean(strings.TrimSpace(rootDir))
	if cleaned == "" || cleaned == "." {
		return nil, errors.New("blob store root directory is required")
	}
	if err := os.MkdirAll(cleaned, blobDirPerm); err != nil {
		return nil, fmt.Errorf("create blob store directory %q: %w", cleaned, err)
	}
	return &BlobStore{root: cleaned, store: store}, nil
}

// Put writes payload as a read-only (0440) content-addressed file under root
// and records its immutable metadata in voucher_blobs.
func (b *BlobStore) Put(
	ctx context.Context,
	entityType, entityID, docType, fileName string,
	payload []byte,
) (VoucherBlob, error) {
	if len(payload) == 0 {
		return VoucherBlob{}, errors.New("blob payload must not be empty")
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	ext := sanitizeBlobExt(filepath.Ext(fileName))
	relPath := filepath.ToSlash(filepath.Join(hexSum[:2], hexSum+ext))
	absDir := filepath.Join(b.root, hexSum[:2])
	absPath := filepath.Join(b.root, hexSum[:2], hexSum+ext)

	if err := os.MkdirAll(absDir, blobDirPerm); err != nil {
		return VoucherBlob{}, fmt.Errorf("create blob shard dir: %w", err)
	}
	if _, statErr := os.Stat(absPath); errors.Is(statErr, os.ErrNotExist) {
		tmpPath := absPath + ".tmp"
		if err := os.WriteFile(tmpPath, payload, blobFilePerm); err != nil {
			return VoucherBlob{}, fmt.Errorf("write temp blob: %w", err)
		}
		if err := os.Chmod(tmpPath, blobFilePerm); err != nil {
			_ = os.Remove(tmpPath)
			return VoucherBlob{}, fmt.Errorf("chmod blob read-only: %w", err)
		}
		if err := os.Rename(tmpPath, absPath); err != nil {
			_ = os.Remove(tmpPath)
			return VoucherBlob{}, fmt.Errorf("commit blob: %w", err)
		}
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	blob := VoucherBlob{
		SHA256:     hexSum,
		EntityType: strings.TrimSpace(entityType),
		EntityID:   strings.TrimSpace(entityID),
		DocType:    strings.TrimSpace(docType),
		FileName:   strings.TrimSpace(fileName),
		RelPath:    relPath,
		SizeBytes:  int64(len(payload)),
		CreatedAt:  nowISO,
	}
	if b.store != nil && b.store.h != nil {
		_, err := b.store.h.Writer().ExecContext(ctx, `
			INSERT OR IGNORE INTO voucher_blobs
				(sha256, entity_type, entity_id, doc_type, file_name, rel_path, size_bytes, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
			blob.SHA256, blob.EntityType, blob.EntityID, blob.DocType,
			blob.FileName, blob.RelPath, blob.SizeBytes, blob.CreatedAt,
		)
		if err != nil {
			return VoucherBlob{}, fmt.Errorf("index voucher blob: %w", err)
		}
		_ = b.store.h.Reader().QueryRowContext(ctx, `
			SELECT id FROM voucher_blobs
			WHERE sha256 = ?1 AND entity_type = ?2 AND entity_id = ?3 AND doc_type = ?4`,
			blob.SHA256, blob.EntityType, blob.EntityID, blob.DocType,
		).Scan(&blob.ID)
	}
	return blob, nil
}

// ErrBlobIntegrity indicates an on-disk WORM blob's SHA-256 no longer matches its indexed hash.
var ErrBlobIntegrity = errors.New("voucher blob SHA-256 integrity verification failed")

// Read loads relPath under root and verifies its SHA-256 against expectedHex before returning bytes.
func (b *BlobStore) Read(relPath, expectedHex string) ([]byte, error) {
	cleaned := filepath.Clean(relPath)
	if strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		return nil, errors.New("invalid blob relative path")
	}
	absPath := filepath.Join(b.root, cleaned)
	data, err := os.ReadFile(absPath) //nolint:gosec // G304: path confined to BlobStore root above.
	if err != nil {
		return nil, fmt.Errorf("read blob %q: %w", relPath, err)
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if want != "" && got != want {
		return nil, fmt.Errorf("%w: got %s want %s", ErrBlobIntegrity, got, want)
	}
	return data, nil
}

// Verify reads relPath under root and verifies its SHA-256 matches expectedHex.
func (b *BlobStore) Verify(relPath, expectedHex string) (bool, error) {
	_, err := b.Read(relPath, expectedHex)
	if err != nil {
		if errors.Is(err, ErrBlobIntegrity) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Root returns the configured filesystem root directory of the WORM blob store.
func (b *BlobStore) Root() string {
	if b == nil {
		return ""
	}
	return b.root
}

func sanitizeBlobExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || len(ext) > 8 || ext[0] != '.' {
		return defaultBlobExt
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return defaultBlobExt
		}
	}
	return ext
}
