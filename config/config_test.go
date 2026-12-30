package config_test

import (
	"errors"
	"testing"

	"github.com/otuschhoff/okuri/config"
)

func TestParseYAMLValidModes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
		mode config.StorageMode
	}{
		{
			name: "mssql with keytab and entra oidc",
			mode: config.StorageModeMSSQL,
			yaml: `
storage:
  mode: mssql
  mssql:
    host: db.example.internal
    database: dispatch
    encrypt: true
    keytab_path: /etc/okuri/okuri.keytab
    principal: svc_okuri@EXAMPLE.INTERNAL
auth:
  oidc:
    enabled: true
    tenant_id: 00000000-0000-0000-0000-000000000001
    client_id: 00000000-0000-0000-0000-000000000002
    redirect_url: https://okuri.example.internal/auth/callback
carrier_bridge:
  mode: soap
  soap_endpoint: https://carrier.example.internal:25000/executor
`,
		},
		{
			name: "mssql+sync with sspi and spnego",
			mode: config.StorageModeMSSQLSync,
			yaml: `
storage:
  mode: mssql+sync
  mssql:
    host: db.example.internal
    database: dispatch
    encrypt: true
    use_sspi: true
  sqlite:
    path: /var/lib/okuri/okuri.db
auth:
  spnego:
    enabled: true
    keytab_path: /etc/okuri/http.keytab
    service_principal: HTTP/okuri.example.internal@EXAMPLE.INTERNAL
carrier_bridge:
  mode: native
  enabled_native: [dhl, fedex, ups]
`,
		},
		{
			name: "pure local sqlite",
			mode: config.StorageModeSQLite,
			yaml: `
storage:
  mode: sqlite
  sqlite:
    path: /var/lib/okuri/okuri.db
auth:
  oidc:
    enabled: true
    tenant_id: tenant-1
    client_id: client-1
    redirect_url: https://okuri.example.internal/auth/callback
`,
		},
		{
			name: "dev_mode permits local http redirect and trust_server_certificate",
			mode: config.StorageModeMSSQL,
			yaml: `
server:
  dev_mode: true
storage:
  mode: mssql
  mssql:
    host: localhost
    database: dispatch
    encrypt: true
    trust_server_certificate: true
    use_sspi: true
auth:
  oidc:
    enabled: true
    tenant_id: tenant-dev
    client_id: client-dev
    redirect_url: http://127.0.0.1:8080/auth/callback
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := config.ParseYAML([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("ParseYAML failed: %v", err)
			}
			if cfg.Storage.Mode != tc.mode {
				t.Fatalf("mode = %q, want %q", cfg.Storage.Mode, tc.mode)
			}
			if cfg.Server.ListenAddr != config.DefaultListenAddr {
				t.Fatalf("ListenAddr default = %q, want %q", cfg.Server.ListenAddr, config.DefaultListenAddr)
			}
		})
	}
}

func TestParseYAMLRejectsInsecureAndMalformed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		yaml    string
		wantErr error
	}{
		{
			name:    "empty file",
			yaml:    "",
			wantErr: config.ErrInvalidConfig,
		},
		{
			name: "unknown field rejected",
			yaml: `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
  bogus_field: 123
auth:
  spnego:
    enabled: true
    keytab_path: /etc/http.keytab
    service_principal: HTTP/okuri@EXAMPLE
`,
			wantErr: config.ErrInvalidConfig,
		},
		{
			name: "mssql without TLS rejected",
			yaml: `
storage:
  mode: mssql
  mssql:
    host: db.example.internal
    database: dispatch
    encrypt: false
    use_sspi: true
auth:
  spnego:
    enabled: true
    keytab_path: /etc/http.keytab
    service_principal: HTTP/okuri@EXAMPLE
`,
			wantErr: config.ErrInsecureConfig,
		},
		{
			name: "trust_server_certificate forbidden in prod",
			yaml: `
storage:
  mode: mssql
  mssql:
    host: db.example.internal
    database: dispatch
    encrypt: true
    trust_server_certificate: true
    use_sspi: true
auth:
  spnego:
    enabled: true
    keytab_path: /etc/http.keytab
    service_principal: HTTP/okuri@EXAMPLE
`,
			wantErr: config.ErrInsecureConfig,
		},
		{
			name: "no auth provider enabled rejected",
			yaml: `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
`,
			wantErr: config.ErrInsecureConfig,
		},
		{
			name: "oidc http redirect forbidden outside dev_mode",
			yaml: `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
auth:
  oidc:
    enabled: true
    tenant_id: t1
    client_id: c1
    redirect_url: http://okuri.example.internal/auth/callback
`,
			wantErr: config.ErrInsecureConfig,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := config.ParseYAML([]byte(tc.yaml)); !errors.Is(err, tc.wantErr) {
				t.Fatalf("ParseYAML err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func FuzzParseYAML(f *testing.F) {
	f.Add([]byte("storage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/a.db\n"))
	f.Add([]byte("not: [valid: yaml"))
	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _ = config.ParseYAML(data)
	})
}
