package main

import (
	"bytes"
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
}
