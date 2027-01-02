// Package config loads and validates okuri's YAML configuration for storage,
// Entra ID OIDC / Kerberos SPNEGO authentication, carrier bridging, and HTTP serving.
package config

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/zugferd-go"
	"gopkg.in/yaml.v3"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrInvalidConfig indicates the loaded configuration failed validation.
	ErrInvalidConfig Error = "invalid configuration"
	// ErrInsecureConfig indicates a security invariant (such as TLS or auth) was violated.
	ErrInsecureConfig Error = "insecure configuration"
)

// StorageMode selects the active database backend and online migration behavior.
type StorageMode string

const (
	// StorageModeMSSQL serves all traffic directly from SQL Server via Kerberos/GSSAPI + TLS.
	StorageModeMSSQL StorageMode = "mssql"
	// StorageModeMSSQLSync serves traffic from SQL Server while running online sync to local SQLite.
	StorageModeMSSQLSync StorageMode = "mssql+sync"
	// StorageModeSQLite serves all traffic purely from local pure-Go SQLite.
	StorageModeSQLite StorageMode = "sqlite"
)

// CarrierMode selects the carrier-bridge backend.
type CarrierMode string

const (
	// CarrierModeDisabled disables outbound carrier label submission.
	CarrierModeDisabled CarrierMode = ""
	// CarrierModeSOAP uses the Mode A SOAP 1.1 workflow-executor adapter.
	CarrierModeSOAP CarrierMode = "soap"
	// CarrierModeNative uses Mode B direct carrier REST providers (DHL, FedEx, UPS).
	CarrierModeNative CarrierMode = "native"
)

// Default operational limits and timeouts (named constants — zero magic numbers).
const (
	DefaultListenAddr      = "127.0.0.1:8080"
	DefaultReadTimeout     = 15 * time.Second
	DefaultWriteTimeout    = 30 * time.Second
	DefaultIdleTimeout     = 120 * time.Second
	DefaultShutdownTimeout = 20 * time.Second
	DefaultMaxBodyBytes    = 4 << 20 // 4 MiB

	DefaultMSSQLPort        = 1433
	DefaultMaxOpenConns     = 20
	DefaultMaxIdleConns     = 5
	DefaultConnMaxLifetime  = 30 * time.Minute
	DefaultConnMaxIdleTime  = 5 * time.Minute
	DefaultSQLiteReadConns  = 4
	DefaultSQLiteBusyTime   = 5 * time.Second
	DefaultSessionIdleTTL   = 30 * time.Minute
	DefaultSessionAbsTTL    = 8 * time.Hour
	DefaultMaxSessions      = 1000
	DefaultCarrierTimeout   = 30 * time.Second
	DefaultCarrierWorkers   = 4
	DefaultCarrierQueueSize = 64
	DefaultInfluxInterval   = 30 * time.Second
	DefaultInfluxTimeout    = 10 * time.Second
	DefaultSyslogTimeout    = 5 * time.Second
	DefaultSyslogFacility   = 16 // local0

	minTCPPort         = 1
	maxTCPPort         = 65535
	maxConfigFileBytes = 1 << 20 // 1 MiB YAML config size cap
	schemeHTTP         = "http"
	schemeHTTPS        = "https"
)

// Config is the root okuri configuration structure.
type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Storage       StorageConfig       `yaml:"storage"`
	Auth          AuthConfig          `yaml:"auth"`
	CarrierBridge CarrierBridgeConfig `yaml:"carrier_bridge"`
	Invoicing     InvoicingConfig     `yaml:"invoicing"`
	InfluxDB      InfluxDBConfig      `yaml:"influxdb"`
	Logging       LoggingConfig       `yaml:"logging"`
}

// InvoicingConfig configures ZUGFeRD / Factur-X / XRechnung hybrid PDF/A-3 and XML e-invoicing.
type InvoicingConfig struct {
	ZUGFeRDEnabled        *bool                          `yaml:"zugferd_enabled"`
	Profile               string                         `yaml:"profile"`
	DefaultCurrency       string                         `yaml:"default_currency"`
	DefaultVATRatePercent *float64                       `yaml:"default_vat_rate_percent"`
	DefaultPaymentDays    int                            `yaml:"default_payment_days"`
	PaymentTermsText      string                         `yaml:"payment_terms_text"`
	Seller                InvoiceSellerConfig            `yaml:"seller"`
	SellersByCompany      map[string]InvoiceSellerConfig `yaml:"sellers_by_company"`
}

// InvoiceSellerConfig supplies SellerTradeParty (BG-4) and bank details for ZUGFeRD e-invoices.
type InvoiceSellerConfig struct {
	ID                      string   `yaml:"id"`
	Name                    string   `yaml:"name"`
	Description             string   `yaml:"description"`
	LegalRegistrationID     string   `yaml:"legal_registration_id"`
	LegalRegistrationScheme string   `yaml:"legal_registration_scheme"`
	Street                  string   `yaml:"street"`
	Postcode                string   `yaml:"postcode"`
	City                    string   `yaml:"city"`
	CountryCode             string   `yaml:"country_code"`
	SubDivision             string   `yaml:"subdivision"`
	VATID                   string   `yaml:"vat_id"`
	TaxNumber               string   `yaml:"tax_number"`
	ElectronicAddress       string   `yaml:"electronic_address"`
	ElectronicAddressScheme string   `yaml:"electronic_address_scheme"`
	ContactName             string   `yaml:"contact_name"`
	ContactPhone            string   `yaml:"contact_phone"`
	ContactEmail            string   `yaml:"contact_email"`
	Fax                     string   `yaml:"fax"`
	Website                 string   `yaml:"website"`
	LogoPath                string   `yaml:"logo_path"`
	LogoText                string   `yaml:"logo_text"`
	LogoTagline             string   `yaml:"logo_tagline"`
	Signatory               string   `yaml:"signatory"`
	TermsText               string   `yaml:"terms_text"`
	LegalFooterLines        []string `yaml:"legal_footer_lines"`
	IBAN                    string   `yaml:"iban"`
	AccountName             string   `yaml:"account_name"`
	BIC                     string   `yaml:"bic"`
}

const (
	defaultInvoiceCurrency = "EUR"
	defaultInvoiceVATRate  = 19.0
	defaultPaymentDays     = 30
	maxVATRatePercent      = 100.0
)

// IsZUGFeRDEnabled reports whether ZUGFeRD PDF/A-3 hybrid e-invoice packaging is active (default true).
func (i InvoicingConfig) IsZUGFeRDEnabled() bool {
	if i.ZUGFeRDEnabled == nil {
		return true
	}
	return *i.ZUGFeRDEnabled
}

// EffectiveProfile returns the normalized ZUGFeRD / Factur-X conformance level (default "EN 16931").
func (i InvoicingConfig) EffectiveProfile() string {
	trimmed := strings.TrimSpace(i.Profile)
	if trimmed == "" {
		return string(zugferd.ConformanceLevelEN16931)
	}
	return strings.ToUpper(trimmed)
}

// EffectiveCurrency returns the 3-letter ISO 4217 fallback invoice currency (default "EUR").
func (i InvoicingConfig) EffectiveCurrency() string {
	c := strings.ToUpper(strings.TrimSpace(i.DefaultCurrency))
	if c == "" {
		return defaultInvoiceCurrency
	}
	return c
}

// EffectiveVATRatePercent returns the default domestic VAT percentage (default 19.0).
func (i InvoicingConfig) EffectiveVATRatePercent() float64 {
	if i.DefaultVATRatePercent == nil {
		return defaultInvoiceVATRate
	}
	return *i.DefaultVATRatePercent
}

// EffectivePaymentDays returns the default payment due-date offset in days (default 30).
func (i InvoicingConfig) EffectivePaymentDays() int {
	if i.DefaultPaymentDays <= 0 {
		return defaultPaymentDays
	}
	return i.DefaultPaymentDays
}

// SellerForCompany returns the merged seller configuration for companyCode, overlaying any
// company-specific entry from SellersByCompany onto the default Seller config.
func (i InvoicingConfig) SellerForCompany(companyCode string) InvoiceSellerConfig {
	out := i.Seller
	key := strings.TrimSpace(companyCode)
	if key == "" || len(i.SellersByCompany) == 0 {
		return out
	}
	ov, ok := i.SellersByCompany[key]
	if !ok {
		for k, v := range i.SellersByCompany {
			if strings.EqualFold(strings.TrimSpace(k), key) {
				ov = v
				ok = true
				break
			}
		}
	}
	if !ok {
		return out
	}
	overlay := func(dst *string, src string) {
		if trimmed := strings.TrimSpace(src); trimmed != "" {
			*dst = trimmed
		}
	}
	overlay(&out.ID, ov.ID)
	overlay(&out.Name, ov.Name)
	overlay(&out.Description, ov.Description)
	overlay(&out.LegalRegistrationID, ov.LegalRegistrationID)
	overlay(&out.LegalRegistrationScheme, ov.LegalRegistrationScheme)
	overlay(&out.Street, ov.Street)
	overlay(&out.Postcode, ov.Postcode)
	overlay(&out.City, ov.City)
	overlay(&out.CountryCode, ov.CountryCode)
	overlay(&out.SubDivision, ov.SubDivision)
	overlay(&out.VATID, ov.VATID)
	overlay(&out.TaxNumber, ov.TaxNumber)
	overlay(&out.ElectronicAddress, ov.ElectronicAddress)
	overlay(&out.ElectronicAddressScheme, ov.ElectronicAddressScheme)
	overlay(&out.ContactName, ov.ContactName)
	overlay(&out.ContactPhone, ov.ContactPhone)
	overlay(&out.ContactEmail, ov.ContactEmail)
	overlay(&out.Fax, ov.Fax)
	overlay(&out.Website, ov.Website)
	overlay(&out.LogoPath, ov.LogoPath)
	overlay(&out.LogoText, ov.LogoText)
	overlay(&out.LogoTagline, ov.LogoTagline)
	overlay(&out.Signatory, ov.Signatory)
	overlay(&out.TermsText, ov.TermsText)
	if len(ov.LegalFooterLines) > 0 {
		out.LegalFooterLines = append([]string(nil), ov.LegalFooterLines...)
	}
	overlay(&out.IBAN, ov.IBAN)
	overlay(&out.AccountName, ov.AccountName)
	overlay(&out.BIC, ov.BIC)
	return out
}

// ServerConfig controls HTTP/HTTPS listener binding, TLS, timeouts, host/subnet
// access restrictions, and request limits.
type ServerConfig struct {
	ListenAddr           string        `yaml:"listen_addr"`
	TLSCertFile          string        `yaml:"tls_cert_file"`
	TLSKeyFile           string        `yaml:"tls_key_file"`
	AllowedHosts         []string      `yaml:"allowed_hosts"`
	AllowedCIDRs         []string      `yaml:"allowed_cidrs"`
	TrustedProxies       []string      `yaml:"trusted_proxies"`
	ReadTimeout          time.Duration `yaml:"read_timeout"`
	WriteTimeout         time.Duration `yaml:"write_timeout"`
	IdleTimeout          time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout      time.Duration `yaml:"shutdown_timeout"`
	MaxBodyBytes         int64         `yaml:"max_body_bytes"`
	DevMode              bool          `yaml:"dev_mode"`
	ReadOnly             bool          `yaml:"read_only"`
	DateFormat           string        `yaml:"date_format"`
	HiddenCompanies      []string      `yaml:"hidden_companies"`
	AddressLookupEnabled *bool         `yaml:"address_lookup_enabled"`
}

// IsAddressLookupEnabled reports whether outbound postal/street autocomplete is enabled (default true).
func (s ServerConfig) IsAddressLookupEnabled() bool {
	if s.AddressLookupEnabled == nil {
		return true
	}
	return *s.AddressLookupEnabled
}

// StorageConfig selects the storage mode and configures MSSQL and/or pure-Go SQLite.
type StorageConfig struct {
	Mode   StorageMode  `yaml:"mode"`
	MSSQL  MSSQLConfig  `yaml:"mssql"`
	SQLite SQLiteConfig `yaml:"sqlite"`
}

// MSSQLConfig configures Kerberos/GSSAPI + mandatory TLS SQL Server connectivity.
// SQL passwords are intentionally omitted by design.
type MSSQLConfig struct {
	Host                   string        `yaml:"host"`
	Port                   int           `yaml:"port"`
	Database               string        `yaml:"database"`
	Encrypt                bool          `yaml:"encrypt"`
	TrustServerCertificate bool          `yaml:"trust_server_certificate"`
	TLSCertSHA256          string        `yaml:"tls_cert_sha256"`
	UseSSPI                bool          `yaml:"use_sspi"`
	KeytabPath             string        `yaml:"keytab_path"`
	Principal              string        `yaml:"principal"`
	Realm                  string        `yaml:"realm"`
	Krb5ConfPath           string        `yaml:"krb5_conf_path"`
	MaxOpenConns           int           `yaml:"max_open_conns"`
	MaxIdleConns           int           `yaml:"max_idle_conns"`
	ConnMaxLifetime        time.Duration `yaml:"conn_max_lifetime"`
	ConnMaxIdleTime        time.Duration `yaml:"conn_max_idle_time"`
}

// SQLiteConfig configures the local pure-Go SQLite backend (1:1 mirror and optional normalized v2 DB).
type SQLiteConfig struct {
	Path         string        `yaml:"path"`
	V2Path       string        `yaml:"v2_path"`
	BackupDir    string        `yaml:"backup_dir"`
	BlobDir      string        `yaml:"blob_dir"`
	MaxReadConns int           `yaml:"max_read_conns"`
	BusyTimeout  time.Duration `yaml:"busy_timeout"`
}

// AuthConfig configures user/admin authentication (Entra ID OIDC and/or Kerberos SPNEGO only).
type AuthConfig struct {
	OIDC           OIDCConfig           `yaml:"oidc"`
	SPNEGO         SPNEGOConfig         `yaml:"spnego"`
	KeytabRotation KeytabRotationConfig `yaml:"keytab_rotation"`
	SessionIdleTTL time.Duration        `yaml:"session_idle_ttl"`
	SessionAbsTTL  time.Duration        `yaml:"session_abs_ttl"`
	MaxSessions    int                  `yaml:"max_sessions"`
}

// KeytabRotationConfig configures automatic and on-demand RFC 3244 (kpasswd)
// password and keytab rotation via adkit for the service principal(s) in the
// service keytab. When enabled, the keytab's parent directory must be writable
// by the okuri service user for atomic rename and <keytab>.lock locking.
type KeytabRotationConfig struct {
	Enabled             bool          `yaml:"enabled"`
	Domain              string        `yaml:"domain"`
	KeytabPath          string        `yaml:"keytab_path"`
	Principal           string        `yaml:"principal"`
	Interval            time.Duration `yaml:"interval"`
	PasswordLength      int           `yaml:"password_length"`
	RetainPreviousKVNOs int           `yaml:"retain_previous_kvnos"`
	DropPreviousKVNOs   bool          `yaml:"drop_previous_kvnos"`
	AdditionalSPNs      []string      `yaml:"additional_spns"`
}

// OIDCConfig configures Microsoft Entra ID OIDC (Authorization Code + PKCE).
type OIDCConfig struct {
	Enabled         bool     `yaml:"enabled"`
	TenantID        string   `yaml:"tenant_id"`
	ClientID        string   `yaml:"client_id"`
	ClientSecretEnv string   `yaml:"client_secret_env"`
	RedirectURL     string   `yaml:"redirect_url"`
	ViewerGroups    []string `yaml:"viewer_groups"`
	OperatorGroups  []string `yaml:"operator_groups"`
	AdminGroups     []string `yaml:"admin_groups"`
}

// SPNEGOConfig configures Kerberos HTTP Negotiate (GSSAPI/SPNEGO) authentication.
type SPNEGOConfig struct {
	Enabled          bool     `yaml:"enabled"`
	Domain           string   `yaml:"domain"`
	KeytabPath       string   `yaml:"keytab_path"`
	ServicePrincipal string   `yaml:"service_principal"`
	Krb5ConfPath     string   `yaml:"krb5_conf_path"`
	ViewerGroups     []string `yaml:"viewer_groups"`
	OperatorGroups   []string `yaml:"operator_groups"`
	AdminGroups      []string `yaml:"admin_groups"`
}

// CarrierProviderConfig holds REST/OAuth2 credentials or env-var names for a native carrier API
// (DHL, FedEx, UPS) used for live rate-shopping, shipping, and tracking event sync.
type CarrierProviderConfig struct {
	BaseURL          string            `yaml:"base_url"`
	TokenURL         string            `yaml:"token_url"`
	APIKey           string            `yaml:"api_key"`
	APIKeyEnv        string            `yaml:"api_key_env"`
	ClientID         string            `yaml:"client_id"`
	ClientIDEnv      string            `yaml:"client_id_env"`
	ClientSecret     string            `yaml:"client_secret"`
	ClientSecretEnv  string            `yaml:"client_secret_env"`
	AccountNumber    string            `yaml:"account_number"`
	AccountNumberEnv string            `yaml:"account_number_env"`
	CompanyAccounts  map[string]string `yaml:"company_accounts"`
}

// CarrierBridgeConfig configures Mode A SOAP and/or Mode B native carrier integrations.
type CarrierBridgeConfig struct {
	Mode          CarrierMode                      `yaml:"mode"`
	Workers       int                              `yaml:"workers"`
	QueueSize     int                              `yaml:"queue_size"`
	Timeout       time.Duration                    `yaml:"timeout"`
	SOAPEndpoint  string                           `yaml:"soap_endpoint"`
	ArchiveDir    string                           `yaml:"archive_dir"`
	PDFRootDir    string                           `yaml:"pdf_root_dir"`
	EnabledNative []string                         `yaml:"enabled_native"`
	Providers     map[string]CarrierProviderConfig `yaml:"providers"`
}

// InfluxDBConfig configures an optional InfluxDB v2 Line Protocol HTTP sender
// (POST <url>/api/v2/write?org=<org>&bucket=<bucket>&precision=ns).
type InfluxDBConfig struct {
	Enabled            bool          `yaml:"enabled"`
	URL                string        `yaml:"url"`
	Org                string        `yaml:"org"`
	Bucket             string        `yaml:"bucket"`
	TokenEnv           string        `yaml:"token_env"`
	MeasurementPrefix  string        `yaml:"measurement_prefix"`
	Interval           time.Duration `yaml:"interval"`
	Timeout            time.Duration `yaml:"timeout"`
	InsecureSkipVerify bool          `yaml:"insecure_skip_verify"`
}

// SyslogConfig configures an optional RFC 5424 syslog audit sender.
type SyslogConfig struct {
	Enabled  bool          `yaml:"enabled"`
	Network  string        `yaml:"network"` // "udp", "tcp", or "tcp+tls"
	Address  string        `yaml:"address"` // e.g. "syslog.example.internal:6514"
	Tag      string        `yaml:"tag"`     // default "okuri"
	Facility int           `yaml:"facility"`
	Timeout  time.Duration `yaml:"timeout"`
}

// LoggingConfig configures structured slog output and optional syslog shipping.
type LoggingConfig struct {
	Level  string       `yaml:"level"`
	Format string       `yaml:"format"`
	Syslog SyslogConfig `yaml:"syslog"`
}

// Load reads and validates a bounded YAML configuration file (max 1 MiB) from path.
func Load(path string) (Config, error) {
	// #nosec G304 -- config path is explicitly supplied by the operator via CLI flag.
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if len(data) > maxConfigFileBytes {
		return Config{}, fmt.Errorf("%w: config file %q exceeds %d byte limit", ErrInvalidConfig, path, maxConfigFileBytes)
	}
	return ParseYAML(data)
}

// ParseYAML decodes a single YAML document with strict unknown-field rejection,
// applies safe defaults, and validates all invariants.
func ParseYAML(data []byte) (Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, fmt.Errorf("%w: empty configuration", ErrInvalidConfig)
		}
		return Config{}, fmt.Errorf("%w: decode yaml: %w", ErrInvalidConfig, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%w: unexpected trailing YAML document", ErrInvalidConfig)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	c.applyServerDefaults()
	c.applyStorageDefaults()
	c.applyAuthAndBridgeDefaults()
}

func (c *Config) applyServerDefaults() {
	if strings.TrimSpace(c.Server.ListenAddr) == "" {
		c.Server.ListenAddr = DefaultListenAddr
	}
	if c.Server.ReadTimeout == 0 {
		c.Server.ReadTimeout = DefaultReadTimeout
	}
	if c.Server.WriteTimeout == 0 {
		c.Server.WriteTimeout = DefaultWriteTimeout
	}
	if c.Server.IdleTimeout == 0 {
		c.Server.IdleTimeout = DefaultIdleTimeout
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = DefaultShutdownTimeout
	}
	if c.Server.MaxBodyBytes == 0 {
		c.Server.MaxBodyBytes = DefaultMaxBodyBytes
	}
}

func (c *Config) applyStorageDefaults() {
	if c.Storage.MSSQL.Port == 0 {
		c.Storage.MSSQL.Port = DefaultMSSQLPort
	}
	if c.Storage.MSSQL.MaxOpenConns == 0 {
		c.Storage.MSSQL.MaxOpenConns = DefaultMaxOpenConns
	}
	if c.Storage.MSSQL.MaxIdleConns == 0 {
		c.Storage.MSSQL.MaxIdleConns = DefaultMaxIdleConns
	}
	if c.Storage.MSSQL.ConnMaxLifetime == 0 {
		c.Storage.MSSQL.ConnMaxLifetime = DefaultConnMaxLifetime
	}
	if c.Storage.MSSQL.ConnMaxIdleTime == 0 {
		c.Storage.MSSQL.ConnMaxIdleTime = DefaultConnMaxIdleTime
	}
	if c.Storage.SQLite.MaxReadConns == 0 {
		c.Storage.SQLite.MaxReadConns = DefaultSQLiteReadConns
	}
	if c.Storage.SQLite.BusyTimeout == 0 {
		c.Storage.SQLite.BusyTimeout = DefaultSQLiteBusyTime
	}
}

func (c *Config) applyAuthAndBridgeDefaults() {
	if c.Auth.SessionIdleTTL == 0 {
		c.Auth.SessionIdleTTL = DefaultSessionIdleTTL
	}
	if c.Auth.SessionAbsTTL == 0 {
		c.Auth.SessionAbsTTL = DefaultSessionAbsTTL
	}
	if c.Auth.MaxSessions == 0 {
		c.Auth.MaxSessions = DefaultMaxSessions
	}
	if c.CarrierBridge.Workers == 0 {
		c.CarrierBridge.Workers = DefaultCarrierWorkers
	}
	if c.CarrierBridge.QueueSize == 0 {
		c.CarrierBridge.QueueSize = DefaultCarrierQueueSize
	}
	if c.CarrierBridge.Timeout == 0 {
		c.CarrierBridge.Timeout = DefaultCarrierTimeout
	}
	if strings.TrimSpace(c.InfluxDB.MeasurementPrefix) == "" {
		c.InfluxDB.MeasurementPrefix = "okuri"
	}
	if c.InfluxDB.Interval == 0 {
		c.InfluxDB.Interval = DefaultInfluxInterval
	}
	if c.InfluxDB.Timeout == 0 {
		c.InfluxDB.Timeout = DefaultInfluxTimeout
	}
	if strings.TrimSpace(c.Logging.Level) == "" {
		c.Logging.Level = "info"
	}
	if strings.TrimSpace(c.Logging.Format) == "" {
		c.Logging.Format = "json"
	}
	if strings.TrimSpace(c.Logging.Syslog.Tag) == "" {
		c.Logging.Syslog.Tag = "okuri"
	}
	if strings.TrimSpace(c.Logging.Syslog.Network) == "" {
		c.Logging.Syslog.Network = "udp"
	}
	if c.Logging.Syslog.Facility == 0 {
		c.Logging.Syslog.Facility = DefaultSyslogFacility
	}
	if c.Logging.Syslog.Timeout == 0 {
		c.Logging.Syslog.Timeout = DefaultSyslogTimeout
	}
}

// Validate enforces all operational and security invariants on c.
func (c Config) Validate() error {
	if err := c.validateServer(); err != nil {
		return err
	}
	if err := c.validateStorage(); err != nil {
		return err
	}
	if err := c.validateAuth(); err != nil {
		return err
	}
	if err := c.validateCarrierBridge(); err != nil {
		return err
	}
	if err := c.validateInvoicing(); err != nil {
		return err
	}
	if err := c.validateInfluxDB(); err != nil {
		return err
	}
	return c.validateLogging()
}

func (c Config) validateInvoicing() error {
	inv := c.Invoicing
	if raw := strings.TrimSpace(inv.Profile); raw != "" {
		upper := strings.ToUpper(raw)
		if upper == "EN16931" {
			upper = string(zugferd.ConformanceLevelEN16931)
		}
		if !zugferd.IsValidConformanceLevel(zugferd.ConformanceLevel(upper)) {
			return fmt.Errorf("%w: unsupported invoicing.profile %q", ErrInvalidConfig, inv.Profile)
		}
	}
	if cur := strings.TrimSpace(inv.DefaultCurrency); cur != "" {
		up := strings.ToUpper(cur)
		if len(up) != 3 || up[0] < 'A' || up[0] > 'Z' || up[1] < 'A' || up[1] > 'Z' || up[2] < 'A' || up[2] > 'Z' {
			return fmt.Errorf("%w: invoicing.default_currency %q must be a 3-letter ISO 4217 code", ErrInvalidConfig, inv.DefaultCurrency)
		}
	}
	if inv.DefaultVATRatePercent != nil {
		r := *inv.DefaultVATRatePercent
		if r < 0 || r > maxVATRatePercent {
			return fmt.Errorf("%w: invoicing.default_vat_rate_percent must be between 0 and 100", ErrInvalidConfig)
		}
	}
	if inv.DefaultPaymentDays < 0 {
		return fmt.Errorf("%w: invoicing.default_payment_days must not be negative", ErrInvalidConfig)
	}
	return nil
}

func (c Config) validateInfluxDB() error {
	if !c.InfluxDB.Enabled {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSpace(c.InfluxDB.URL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) {
		return fmt.Errorf("%w: influxdb.url must be a valid http(s) URL", ErrInvalidConfig)
	}
	if strings.TrimSpace(c.InfluxDB.Org) == "" || strings.TrimSpace(c.InfluxDB.Bucket) == "" {
		return fmt.Errorf("%w: influxdb.org and influxdb.bucket are required when influxdb is enabled", ErrInvalidConfig)
	}
	if c.InfluxDB.Interval <= 0 || c.InfluxDB.Timeout <= 0 {
		return fmt.Errorf("%w: influxdb.interval and influxdb.timeout must be positive", ErrInvalidConfig)
	}
	if c.InfluxDB.InsecureSkipVerify && !c.Server.DevMode {
		return fmt.Errorf("%w: influxdb.insecure_skip_verify requires server.dev_mode=true", ErrInvalidConfig)
	}
	return nil
}

func (c Config) validateServer() error {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(c.Server.ListenAddr))
	if err != nil {
		return fmt.Errorf("%w: invalid server.listen_addr %q: %w", ErrInvalidConfig, c.Server.ListenAddr, err)
	}
	port, portErr := strconv.Atoi(portStr)
	if portErr != nil || port < minTCPPort || port > maxTCPPort {
		return fmt.Errorf("%w: server.listen_addr port %q out of range", ErrInvalidConfig, portStr)
	}
	if c.Server.ReadTimeout <= 0 || c.Server.WriteTimeout <= 0 ||
		c.Server.IdleTimeout <= 0 || c.Server.ShutdownTimeout <= 0 {
		return fmt.Errorf("%w: server timeouts must be positive", ErrInvalidConfig)
	}
	if c.Server.MaxBodyBytes <= 0 {
		return fmt.Errorf("%w: server.max_body_bytes must be positive", ErrInvalidConfig)
	}
	if _, err := ParseCIDRList(c.Server.AllowedCIDRs); err != nil {
		return fmt.Errorf("%w: server.allowed_cidrs: %w", ErrInvalidConfig, err)
	}
	if _, err := ParseCIDRList(c.Server.TrustedProxies); err != nil {
		return fmt.Errorf("%w: server.trusted_proxies: %w", ErrInvalidConfig, err)
	}
	for _, rawHost := range c.Server.AllowedHosts {
		h := strings.TrimSpace(rawHost)
		if h == "" || strings.ContainsAny(h, " \t\r\n\x00/@?#\\") {
			return fmt.Errorf("%w: invalid server.allowed_hosts entry %q", ErrInvalidConfig, rawHost)
		}
	}
	return nil
}

const sha256HexLen = 64

// NormalizeSHA256Pin validates and normalizes a SHA-256 certificate pin
// (64 hex digits, optional ':' or whitespace separators) into lowercase hex.
func NormalizeSHA256Pin(raw string) (string, error) {
	cleaned := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), ":", ""), " ", ""))
	if len(cleaned) != sha256HexLen {
		return "", fmt.Errorf("expected %d hex characters, got %d", sha256HexLen, len(cleaned))
	}
	if _, err := hex.DecodeString(cleaned); err != nil {
		return "", fmt.Errorf("invalid hex pin: %w", err)
	}
	return cleaned, nil
}

// ParseCIDRList parses IP addresses (treated as /32 or /128) and CIDR prefixes.
func ParseCIDRList(entries []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, errors.New("empty CIDR/IP entry")
		}
		if strings.Contains(trimmed, "/") {
			pfx, err := netip.ParsePrefix(trimmed)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q: %w", trimmed, err)
			}
			out = append(out, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid IP address %q: %w", trimmed, err)
		}
		out = append(out, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
	}
	return out, nil
}

func (c Config) validateStorage() error {
	switch c.Storage.Mode {
	case StorageModeMSSQL:
		return c.validateMSSQL()
	case StorageModeMSSQLSync:
		if err := c.validateMSSQL(); err != nil {
			return err
		}
		return c.validateSQLite()
	case StorageModeSQLite:
		return c.validateSQLite()
	default:
		return fmt.Errorf("%w: unsupported storage.mode %q", ErrInvalidConfig, c.Storage.Mode)
	}
}

func (c Config) validateMSSQL() error {
	m := c.Storage.MSSQL
	if strings.ContainsAny(m.Host, "\r\n\x00") {
		return fmt.Errorf("%w: storage.mssql.host contains control characters", ErrInvalidConfig)
	}
	host := strings.TrimSpace(m.Host)
	if host == "" {
		return fmt.Errorf("%w: storage.mssql.host is required", ErrInvalidConfig)
	}
	if strings.ContainsAny(host, " \t@/?#\\") {
		return fmt.Errorf("%w: storage.mssql.host %q contains disallowed characters", ErrInvalidConfig, host)
	}
	if m.Port < minTCPPort || m.Port > maxTCPPort {
		return fmt.Errorf("%w: storage.mssql.port %d out of range", ErrInvalidConfig, m.Port)
	}
	if strings.TrimSpace(m.Database) == "" {
		return fmt.Errorf("%w: storage.mssql.database is required", ErrInvalidConfig)
	}
	if !m.Encrypt {
		return fmt.Errorf("%w: storage.mssql.encrypt must be true (mandatory TLS)", ErrInsecureConfig)
	}
	if m.TrustServerCertificate && !c.Server.DevMode {
		return fmt.Errorf(
			"%w: storage.mssql.trust_server_certificate is forbidden outside dev_mode",
			ErrInsecureConfig,
		)
	}
	if strings.TrimSpace(m.TLSCertSHA256) != "" {
		if _, err := NormalizeSHA256Pin(m.TLSCertSHA256); err != nil {
			return fmt.Errorf("%w: storage.mssql.tls_cert_sha256: %w", ErrInvalidConfig, err)
		}
	}
	if !m.UseSSPI && (strings.TrimSpace(m.KeytabPath) == "" || strings.TrimSpace(m.Principal) == "") {
		return fmt.Errorf(
			"%w: storage.mssql requires either use_sspi=true or keytab_path + principal",
			ErrInvalidConfig,
		)
	}
	if m.MaxOpenConns <= 0 || m.MaxIdleConns < 0 || m.MaxIdleConns > m.MaxOpenConns {
		return fmt.Errorf("%w: invalid storage.mssql pool bounds", ErrInvalidConfig)
	}
	if m.ConnMaxLifetime < 0 || m.ConnMaxIdleTime < 0 {
		return fmt.Errorf("%w: storage.mssql connection lifetimes must not be negative", ErrInvalidConfig)
	}
	return nil
}

func (c Config) validateSQLite() error {
	sq := c.Storage.SQLite
	if strings.TrimSpace(sq.Path) == "" || strings.ContainsRune(sq.Path, '\x00') {
		return fmt.Errorf("%w: storage.sqlite.path is required and must not contain NUL bytes", ErrInvalidConfig)
	}
	if strings.ContainsRune(sq.BackupDir, '\x00') {
		return fmt.Errorf("%w: storage.sqlite.backup_dir must not contain NUL bytes", ErrInvalidConfig)
	}
	if sq.MaxReadConns <= 0 {
		return fmt.Errorf("%w: storage.sqlite.max_read_conns must be positive", ErrInvalidConfig)
	}
	if sq.BusyTimeout <= 0 {
		return fmt.Errorf("%w: storage.sqlite.busy_timeout must be positive", ErrInvalidConfig)
	}
	return nil
}

func (c Config) validateAuth() error {
	if !c.Auth.OIDC.Enabled && !c.Auth.SPNEGO.Enabled {
		return fmt.Errorf("%w: at least one auth provider (oidc or spnego) must be enabled", ErrInsecureConfig)
	}
	if c.Auth.OIDC.Enabled {
		if err := validateOIDC(c.Auth.OIDC, c.Server.DevMode); err != nil {
			return err
		}
	}
	if c.Auth.SPNEGO.Enabled {
		if strings.TrimSpace(c.Auth.SPNEGO.KeytabPath) == "" ||
			strings.TrimSpace(c.Auth.SPNEGO.ServicePrincipal) == "" {
			return fmt.Errorf("%w: auth.spnego requires keytab_path and service_principal", ErrInvalidConfig)
		}
	}
	if c.Auth.SessionIdleTTL <= 0 || c.Auth.SessionAbsTTL < c.Auth.SessionIdleTTL {
		return fmt.Errorf("%w: invalid auth session TTLs", ErrInvalidConfig)
	}
	if c.Auth.MaxSessions <= 0 {
		return fmt.Errorf("%w: auth.max_sessions must be positive", ErrInvalidConfig)
	}
	return c.validateKeytabRotation()
}

const (
	minRotatedPasswordLen = 12
	maxRotatedPasswordLen = 128
)

// EffectiveKeytabRotation resolves keytab rotation settings by inheriting
// unspecified keytab_path, domain, principal, and SPNEGO service_principal from
// auth.spnego and storage.mssql so operators do not need to duplicate values.
func (c Config) EffectiveKeytabRotation() KeytabRotationConfig {
	kr := c.Auth.KeytabRotation
	kr.KeytabPath = strings.TrimSpace(kr.KeytabPath)
	if kr.KeytabPath == "" {
		kr.KeytabPath = strings.TrimSpace(c.Auth.SPNEGO.KeytabPath)
	}
	if kr.KeytabPath == "" {
		kr.KeytabPath = strings.TrimSpace(c.Storage.MSSQL.KeytabPath)
	}

	kr.Domain = strings.TrimSpace(kr.Domain)
	if kr.Domain == "" {
		kr.Domain = strings.TrimSpace(c.Auth.SPNEGO.Domain)
	}
	if kr.Domain == "" {
		kr.Domain = strings.TrimSpace(c.Storage.MSSQL.Realm)
	}

	kr.Principal = strings.TrimSpace(kr.Principal)
	if kr.Principal == "" {
		kr.Principal = strings.TrimSpace(c.Storage.MSSQL.Principal)
	}

	// Merge explicitly configured additional_spns with auth.spnego.service_principal
	// when SPNEGO shares the same keytab file, deduplicating case-insensitively.
	seen := make(map[string]struct{}, len(kr.AdditionalSPNs)+1)
	if kr.Principal != "" {
		seen[strings.ToLower(kr.Principal)] = struct{}{}
	}
	spns := make([]string, 0, len(kr.AdditionalSPNs)+1)
	addSPN := func(raw string) {
		s := strings.TrimSpace(raw)
		if s == "" {
			return
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		spns = append(spns, s)
	}
	for _, s := range kr.AdditionalSPNs {
		addSPN(s)
	}
	if c.Auth.SPNEGO.Enabled &&
		strings.TrimSpace(c.Auth.SPNEGO.KeytabPath) != "" &&
		strings.TrimSpace(c.Auth.SPNEGO.KeytabPath) == kr.KeytabPath {
		addSPN(c.Auth.SPNEGO.ServicePrincipal)
	}
	kr.AdditionalSPNs = spns
	return kr
}

func (c Config) validateKeytabRotation() error {
	kr := c.EffectiveKeytabRotation()
	if kr.Interval < 0 || kr.PasswordLength < 0 || kr.RetainPreviousKVNOs < 0 {
		return fmt.Errorf("%w: auth.keytab_rotation interval, password_length, and retain_previous_kvnos must be non-negative", ErrInvalidConfig)
	}
	if kr.DropPreviousKVNOs && kr.RetainPreviousKVNOs > 0 {
		return fmt.Errorf("%w: auth.keytab_rotation cannot combine drop_previous_kvnos with retain_previous_kvnos > 0", ErrInvalidConfig)
	}
	if kr.PasswordLength != 0 && (kr.PasswordLength < minRotatedPasswordLen || kr.PasswordLength > maxRotatedPasswordLen) {
		return fmt.Errorf(
			"%w: auth.keytab_rotation.password_length must be between %d and %d",
			ErrInvalidConfig, minRotatedPasswordLen, maxRotatedPasswordLen,
		)
	}
	if !kr.Enabled {
		return nil
	}
	if kr.KeytabPath == "" || strings.ContainsRune(kr.KeytabPath, '\x00') {
		return fmt.Errorf("%w: auth.keytab_rotation requires a valid keytab_path", ErrInvalidConfig)
	}
	if kr.Domain == "" {
		return fmt.Errorf("%w: auth.keytab_rotation requires domain (or auth.spnego.domain / storage.mssql.realm)", ErrInvalidConfig)
	}
	return nil
}

func validateOIDC(o OIDCConfig, devMode bool) error {
	if strings.TrimSpace(o.TenantID) == "" || strings.TrimSpace(o.ClientID) == "" {
		return fmt.Errorf("%w: auth.oidc requires tenant_id and client_id", ErrInvalidConfig)
	}
	u, err := url.Parse(strings.TrimSpace(o.RedirectURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%w: auth.oidc.redirect_url must be a valid URL", ErrInvalidConfig)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTPS && scheme != schemeHTTP {
		return fmt.Errorf("%w: auth.oidc.redirect_url must use http or https", ErrInvalidConfig)
	}
	if scheme != schemeHTTPS && !devMode {
		return fmt.Errorf("%w: auth.oidc.redirect_url must use https outside dev_mode", ErrInsecureConfig)
	}
	return nil
}

func (c Config) validateCarrierBridge() error {
	cb := c.CarrierBridge
	if cb.Mode == CarrierModeDisabled {
		return nil
	}
	if cb.Workers <= 0 || cb.QueueSize <= 0 || cb.Timeout <= 0 {
		return fmt.Errorf("%w: carrier_bridge workers, queue_size, and timeout must be positive", ErrInvalidConfig)
	}
	switch cb.Mode {
	case CarrierModeDisabled:
		return nil
	case CarrierModeSOAP:
		u, err := url.Parse(strings.TrimSpace(cb.SOAPEndpoint))
		if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
			return fmt.Errorf("%w: carrier_bridge.soap_endpoint must be a valid http(s) URL", ErrInvalidConfig)
		}
		return nil
	case CarrierModeNative:
		if len(cb.EnabledNative) == 0 {
			return fmt.Errorf("%w: carrier_bridge.enabled_native must list at least one carrier", ErrInvalidConfig)
		}
		seen := make(map[string]struct{}, len(cb.EnabledNative))
		for _, name := range cb.EnabledNative {
			norm := strings.ToLower(strings.TrimSpace(name))
			switch norm {
			case "dhl", "fedex", "ups":
				if _, dup := seen[norm]; dup {
					return fmt.Errorf("%w: duplicate native carrier %q", ErrInvalidConfig, norm)
				}
				seen[norm] = struct{}{}
			default:
				return fmt.Errorf("%w: unsupported native carrier %q", ErrInvalidConfig, name)
			}
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported carrier_bridge.mode %q", ErrInvalidConfig, cb.Mode)
	}
}

func (c Config) validateLogging() error {
	switch strings.ToLower(strings.TrimSpace(c.Logging.Level)) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("%w: unsupported logging.level %q", ErrInvalidConfig, c.Logging.Level)
	}
	switch strings.ToLower(strings.TrimSpace(c.Logging.Format)) {
	case "json", "text":
	default:
		return fmt.Errorf("%w: unsupported logging.format %q", ErrInvalidConfig, c.Logging.Format)
	}
	return nil
}
