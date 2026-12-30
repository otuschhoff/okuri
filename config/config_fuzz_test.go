package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/okuri/config"
)

func FuzzLoadConfigYAML(f *testing.F) {
	f.Add([]byte("storage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/okuri.db\nauth:\n  oidc:\n    enabled: true\n    tenant_id: t\n    client_id: c\n    redirect_url: https://okuri.example.internal/auth/callback\n"))
	f.Add([]byte("unknown_field: true\n"))
	f.Add([]byte("storage:\n  mode: mssql\n  mssql:\n    encrypt: false\n"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, raw []byte) {
		p := filepath.Join(t.TempDir(), "fuzz.yaml")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			return
		}
		// Must never panic regardless of malformed YAML or invalid combinations.
		_, _ = config.Load(p)
	})
}
