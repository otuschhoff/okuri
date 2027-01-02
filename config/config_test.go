package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestConfigHardeningSizeCapMultiDocListenAddrAndBridgeValidation(t *testing.T) {
	t.Parallel()

	// 1. Oversized config file (>1 MiB) rejected before YAML decode.
	oversizedPath := filepath.Join(t.TempDir(), "huge.yaml")
	if err := os.WriteFile(oversizedPath, []byte(strings.Repeat("#", (1<<20)+64)), 0o600); err != nil {
		t.Fatalf("write huge.yaml: %v", err)
	}
	if _, err := config.Load(oversizedPath); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("Load(oversized) = %v, want ErrInvalidConfig", err)
	}

	// 2. Trailing multi-document YAML rejected.
	multiDoc := `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
auth:
  spnego:
    enabled: true
    keytab_path: /etc/http.keytab
    service_principal: HTTP/okuri@EXAMPLE
---
extra: true
`
	if _, err := config.ParseYAML([]byte(multiDoc)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("ParseYAML(multi-doc) = %v, want ErrInvalidConfig", err)
	}

	// 3. Invalid listen_addr, bad MSSQL host, javascript: OIDC redirect in dev_mode,
	//    negative native bridge workers, and duplicate native carriers all rejected.
	badConfigs := []struct {
		name string
		yaml string
	}{
		{
			name: "invalid listen_addr port",
			yaml: "server:\n  listen_addr: 127.0.0.1:99999\nstorage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/a.db\nauth:\n  spnego:\n    enabled: true\n    keytab_path: /k\n    service_principal: HTTP/a@B\n",
		},
		{
			name: "mssql host URI injection",
			yaml: "storage:\n  mode: mssql\n  mssql:\n    host: db@evil\n    database: d\n    encrypt: true\n    use_sspi: true\nauth:\n  spnego:\n    enabled: true\n    keytab_path: /k\n    service_principal: HTTP/a@B\n",
		},
		{
			name: "javascript redirect_url even in dev_mode",
			yaml: "server:\n  dev_mode: true\nstorage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/a.db\nauth:\n  oidc:\n    enabled: true\n    tenant_id: t\n    client_id: c\n    redirect_url: javascript://evil.com/cb\n",
		},
		{
			name: "negative workers in native carrier mode",
			yaml: "storage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/a.db\nauth:\n  spnego:\n    enabled: true\n    keytab_path: /k\n    service_principal: HTTP/a@B\ncarrier_bridge:\n  mode: native\n  workers: -2\n  enabled_native: [dhl]\n",
		},
		{
			name: "duplicate native carrier",
			yaml: "storage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/a.db\nauth:\n  spnego:\n    enabled: true\n    keytab_path: /k\n    service_principal: HTTP/a@B\ncarrier_bridge:\n  mode: native\n  enabled_native: [dhl, DHL]\n",
		},
	}
	for _, tc := range badConfigs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := config.ParseYAML([]byte(tc.yaml)); !errors.Is(err, config.ErrInvalidConfig) {
				t.Fatalf("ParseYAML(%s) = %v, want ErrInvalidConfig", tc.name, err)
			}
		})
	}
}

func TestConfigAccessControlAndTLSPinValidation(t *testing.T) {
	t.Parallel()

	validYAML := `
server:
  allowed_hosts: ["okuri.example.test", "*.internal.test"]
  allowed_cidrs: ["127.0.0.1/32", "10.0.0.0/8", "::1"]
  trusted_proxies: ["192.0.2.10"]
storage:
  mode: mssql
  mssql:
    host: db.example.test
    database: dispatch
    encrypt: true
    tls_cert_sha256: "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99"
    use_sspi: true
auth:
  spnego:
    enabled: true
    keytab_path: /etc/okuri/http.keytab
    service_principal: HTTP/okuri.example.test
`
	if _, err := config.ParseYAML([]byte(validYAML)); err != nil {
		t.Fatalf("valid config failed: %v", err)
	}

	badCIDR := strings.Replace(validYAML, "10.0.0.0/8", "not-a-cidr/99", 1)
	if _, err := config.ParseYAML([]byte(badCIDR)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("bad CIDR err = %v, want ErrInvalidConfig", err)
	}

	badHost := strings.Replace(validYAML, "okuri.example.test", "bad/host", 1)
	if _, err := config.ParseYAML([]byte(badHost)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("bad host err = %v, want ErrInvalidConfig", err)
	}

	badPin := strings.Replace(validYAML, "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99", "deadbeef", 1)
	if _, err := config.ParseYAML([]byte(badPin)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("bad pin err = %v, want ErrInvalidConfig", err)
	}
}

func TestConfigKeytabRotationInheritanceAndValidation(t *testing.T) {
	t.Parallel()

	yamlCfg := `
storage:
  mode: mssql
  mssql:
    host: db.example.test
    database: dispatch
    encrypt: true
    keytab_path: /var/lib/okuri/keytab/okuri.keytab
    principal: svc_okuri
    realm: EXAMPLE.INTERNAL
auth:
  spnego:
    enabled: true
    domain: example.internal
    keytab_path: /var/lib/okuri/keytab/okuri.keytab
    service_principal: HTTP/okuri.example.test
  keytab_rotation:
    enabled: true
    interval: 720h
    retain_previous_kvnos: 1
    additional_spns:
      - "http/okuri.example.test"
      - "HTTP/alt.example.test"
`
	cfg, err := config.ParseYAML([]byte(yamlCfg))
	if err != nil {
		t.Fatalf("ParseYAML valid keytab_rotation: %v", err)
	}
	eff := cfg.EffectiveKeytabRotation()
	if !eff.Enabled || eff.KeytabPath != "/var/lib/okuri/keytab/okuri.keytab" || eff.Domain != "example.internal" || eff.Principal != "svc_okuri" {
		t.Fatalf("unexpected inherited EffectiveKeytabRotation: %+v", eff)
	}
	// Duplicate HTTP/okuri.example.test (case-insensitive) must be deduplicated cleanly.
	if len(eff.AdditionalSPNs) != 2 || eff.AdditionalSPNs[0] != "http/okuri.example.test" || eff.AdditionalSPNs[1] != "HTTP/alt.example.test" {
		t.Errorf("unexpected AdditionalSPNs: %+v", eff.AdditionalSPNs)
	}

	// Mutually exclusive retain_previous_kvnos + drop_previous_kvnos rejected.
	badMutEx := yamlCfg + "    drop_previous_kvnos: true\n"
	if _, err := config.ParseYAML([]byte(badMutEx)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for mutually exclusive kvno retention flags, got %v", err)
	}

	// Too-short password_length rejected.
	badLen := yamlCfg + "    password_length: 8\n"
	if _, err := config.ParseYAML([]byte(badLen)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for password_length=8, got %v", err)
	}

	// Enabled without domain/keytab rejected.
	missingDomain := `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
auth:
  oidc:
    enabled: true
    tenant_id: t1
    client_id: c1
    redirect_url: https://okuri.example.test/auth/callback
  keytab_rotation:
    enabled: true
    keytab_path: /var/lib/okuri/keytab/okuri.keytab
`
	if _, err := config.ParseYAML([]byte(missingDomain)); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when domain missing, got %v", err)
	}
}

func TestInvoicingConfigValidationAndCompanyOverlay(t *testing.T) {
	t.Parallel()

	yamlCfg := `
storage:
  mode: sqlite
  sqlite:
    path: /tmp/okuri.db
auth:
  spnego:
    enabled: true
    keytab_path: /etc/http.keytab
    service_principal: HTTP/okuri@EXAMPLE
invoicing:
  profile: "EN 16931"
  default_currency: "EUR"
  default_vat_rate_percent: 19
  default_payment_days: 30
  seller:
    name: "Default Logistics GmbH"
    city: "Langen"
    postcode: "63225"
    country_code: "DE"
    vat_id: "DE123456789"
  sellers_by_company:
    "002":
      name: "Branch Munich GmbH"
      city: "Munich"
`
	cfg, err := config.ParseYAML([]byte(yamlCfg))
	if err != nil {
		t.Fatalf("ParseYAML valid invoicing config: %v", err)
	}
	if !cfg.Invoicing.IsZUGFeRDEnabled() {
		t.Fatal("expected ZUGFeRD enabled by default")
	}
	if cfg.Invoicing.EffectiveProfile() != "EN 16931" || cfg.Invoicing.EffectiveCurrency() != "EUR" || cfg.Invoicing.EffectiveVATRatePercent() != 19.0 {
		t.Fatalf("unexpected effective invoicing defaults: %+v", cfg.Invoicing)
	}
	s2 := cfg.Invoicing.SellerForCompany("002")
	if s2.Name != "Branch Munich GmbH" || s2.City != "Munich" || s2.VATID != "DE123456789" {
		t.Fatalf("unexpected SellerForCompany(002) overlay: %+v", s2)
	}

	for _, bad := range []struct {
		name  string
		extra string
	}{
		{"invalid profile", "invoicing:\n  profile: \"BOGUS\"\n"},
		{"invalid currency", "invoicing:\n  default_currency: \"EURO\"\n"},
		{"negative vat", "invoicing:\n  default_vat_rate_percent: -1\n"},
		{"vat > 100", "invoicing:\n  default_vat_rate_percent: 150\n"},
		{"negative payment days", "invoicing:\n  default_payment_days: -5\n"},
	} {
		t.Run(bad.name, func(t *testing.T) {
			t.Parallel()
			base := "storage:\n  mode: sqlite\n  sqlite:\n    path: /tmp/okuri.db\nauth:\n  spnego:\n    enabled: true\n    keytab_path: /etc/http.keytab\n    service_principal: HTTP/okuri@EXAMPLE\n" + bad.extra
			if _, pErr := config.ParseYAML([]byte(base)); !errors.Is(pErr, config.ErrInvalidConfig) {
				t.Fatalf("ParseYAML(%s) = %v, want ErrInvalidConfig", bad.name, pErr)
			}
		})
	}
}
