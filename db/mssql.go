package db

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	// Register go-mssqldb driver and pure-Go Kerberos integrated auth provider.
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/microsoft/go-mssqldb/integratedauth/krb5"

	"github.com/otuschhoff/okuri/config"
)

const (
	mssqlDriverName      = "sqlserver"
	mssqlAuthKrb5        = "krb5"
	mssqlAuthWinSSPI     = "winsspi"
	mssqlParamAppName    = "app name"
	mssqlAppName         = "okuri"
	mssqlParamDatabase   = "database"
	mssqlParamEncrypt    = "encrypt"
	mssqlParamTrustCert  = "TrustServerCertificate"
	mssqlParamAuth       = "authenticator"
	mssqlParamKrb5Keytab = "krb5-keytabfile"
	mssqlParamKrb5Realm  = "krb5-realm"
	mssqlParamKrb5Conf   = "krb5-configfile"
	mssqlEncryptTrue     = "true"
	mssqlTrustCertFalse  = "false"
	mssqlTrustCertTrue   = "true"
	mssqlMaxPort         = 65535
)

// BuildMSSQLDSN builds a Kerberos/GSSAPI + mandatory TLS SQL Server DSN from cfg.
// SQL passwords are never accepted or embedded.
func BuildMSSQLDSN(cfg config.MSSQLConfig, devMode bool) (string, error) {
	if strings.ContainsAny(cfg.Host, "\r\n\x00") {
		return "", fmt.Errorf("%w: mssql host contains control characters", config.ErrInvalidConfig)
	}
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return "", fmt.Errorf("%w: mssql host is required", config.ErrInvalidConfig)
	}
	if strings.ContainsAny(host, " \t@/?#\\") {
		return "", fmt.Errorf("%w: mssql host %q contains disallowed characters", config.ErrInvalidConfig, host)
	}
	if cfg.Port <= 0 || cfg.Port > mssqlMaxPort {
		return "", fmt.Errorf("%w: mssql port %d out of range", config.ErrInvalidConfig, cfg.Port)
	}
	if strings.TrimSpace(cfg.Database) == "" {
		return "", fmt.Errorf("%w: mssql database is required", config.ErrInvalidConfig)
	}
	if !cfg.Encrypt {
		return "", fmt.Errorf("%w: mssql encrypt must be true", config.ErrInsecureConfig)
	}
	if cfg.TrustServerCertificate && !devMode {
		return "", fmt.Errorf("%w: mssql trust_server_certificate forbidden outside dev_mode", config.ErrInsecureConfig)
	}

	q := url.Values{}
	q.Set(mssqlParamDatabase, strings.TrimSpace(cfg.Database))
	q.Set(mssqlParamAppName, mssqlAppName)
	q.Set(mssqlParamEncrypt, mssqlEncryptTrue)
	if cfg.TrustServerCertificate {
		q.Set(mssqlParamTrustCert, mssqlTrustCertTrue)
	} else {
		q.Set(mssqlParamTrustCert, mssqlTrustCertFalse)
	}

	userInfo, err := applyMSSQLAuthParams(q, cfg)
	if err != nil {
		return "", err
	}

	u := url.URL{
		Scheme:   mssqlDriverName,
		User:     userInfo,
		Host:     net.JoinHostPort(host, strconv.Itoa(cfg.Port)),
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}

func applyMSSQLAuthParams(q url.Values, cfg config.MSSQLConfig) (*url.Userinfo, error) {
	if cfg.UseSSPI {
		q.Set(mssqlParamAuth, mssqlAuthWinSSPI)
		return nil, nil //nolint:nilnil // SSPI uses ambient Windows identity without a URL userinfo component.
	}
	if strings.TrimSpace(cfg.KeytabPath) == "" || strings.TrimSpace(cfg.Principal) == "" {
		return nil, fmt.Errorf("%w: mssql keytab_path and principal are required", config.ErrInvalidConfig)
	}
	q.Set(mssqlParamAuth, mssqlAuthKrb5)
	q.Set(mssqlParamKrb5Keytab, strings.TrimSpace(cfg.KeytabPath))
	if realm := strings.TrimSpace(cfg.Realm); realm != "" {
		q.Set(mssqlParamKrb5Realm, realm)
	}
	if krbConf := strings.TrimSpace(cfg.Krb5ConfPath); krbConf != "" {
		q.Set(mssqlParamKrb5Conf, krbConf)
	}
	return url.User(strings.TrimSpace(cfg.Principal)), nil
}

// OpenMSSQL opens a Kerberos/GSSAPI + mandatory TLS SQL Server pool with explicit pool limits.
func OpenMSSQL(ctx context.Context, cfg config.MSSQLConfig, devMode bool) (*Handle, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	dsn, err := BuildMSSQLDSN(cfg, devMode)
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open(mssqlDriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open mssql pool: %w", err)
	}
	pool.SetMaxOpenConns(cfg.MaxOpenConns)
	pool.SetMaxIdleConns(cfg.MaxIdleConns)
	pool.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	pool.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("ping mssql: %w", err)
	}
	return NewHandle(DialectMSSQL, pool, pool)
}
