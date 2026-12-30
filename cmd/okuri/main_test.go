package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIVersionAndVerifyConfig(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"version"}, &stdout, &stderr); code != exitCodeOK {
		t.Fatalf("version exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "okuri ") {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}

	cfgFile := filepath.Join(t.TempDir(), "okuri.yaml")
	validYAML := `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
auth:
  oidc:
    enabled: true
    tenant_id: t1
    client_id: c1
    redirect_url: https://okuri.example.internal/auth/callback
`
	if err := os.WriteFile(cfgFile, []byte(validYAML), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"verify-config", "--config", cfgFile}, &stdout, &stderr); code != exitCodeOK {
		t.Fatalf("verify-config exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "configuration valid") {
		t.Fatalf("expected structured valid log, got: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"verify-config", "--config", filepath.Join(t.TempDir(), "missing.yaml")}, &stdout, &stderr); code != exitCodeError {
		t.Fatalf("missing config exit code = %d, want %d", code, exitCodeError)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"serve"}, &stdout, &stderr); code != exitCodeError {
		t.Fatalf("pending serve exit code = %d, want %d", code, exitCodeError)
	}

	// verify-db succeeds against a real local pure-Go SQLite database.
	dbPath := filepath.Join(t.TempDir(), "verify.db")
	sqliteYAML := strings.Replace(validYAML, "/tmp/okuri.db", filepath.ToSlash(dbPath), 1)
	if err := os.WriteFile(cfgFile, []byte(sqliteYAML), 0o600); err != nil {
		t.Fatalf("rewrite sqlite config: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"verify-db", "--config", cfgFile}, &stdout, &stderr); code != exitCodeOK {
		t.Fatalf("verify-db exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "database verified") || !strings.Contains(stderr.String(), `"dialect":"sqlite"`) {
		t.Fatalf("unexpected verify-db output: %s", stderr.String())
	}

	// Nil stdout/stderr writers must not panic.
	if code := run([]string{"version"}, nil, nil); code != exitCodeOK {
		t.Fatalf("version with nil writers = %d, want %d", code, exitCodeOK)
	}

	// healthcheck succeeds against a live HTTP 200 endpoint.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"healthcheck", "--url", ts.URL}, &stdout, &stderr); code != exitCodeOK {
		t.Fatalf("healthcheck exit code = %d, stderr = %s", code, stderr.String())
	}
}
