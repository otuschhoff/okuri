package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/spf13/cobra"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	v2 "github.com/otuschhoff/okuri/v2"
)

const (
	archiveCommandTimeout   = 15 * time.Minute
	archiveSourceMaxOpenDBs = 2
)

type archiveSQLFlags struct {
	host            string
	port            int
	database        string
	principal       string
	realm           string
	keytab          string
	krb5Conf        string
	tlsCertSHA256   string
	trustServerCert bool
	tables          v2.ArchiveTableNames
}

func newArchiveCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	archiveCmd := &cobra.Command{
		Use:   "archive",
		Short: "Import and verify immutable WORM historical carrier shipping proofs",
	}
	archiveCmd.AddCommand(
		newArchiveImportSQLCommand(logger, stdout, cfgPath),
		newArchiveVerifyCommand(logger, stdout, cfgPath),
	)
	return archiveCmd
}

func newArchiveImportSQLCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	var f archiveSQLFlags
	cmd := &cobra.Command{
		Use:   "import-sql",
		Short: "Import historical carrier shipments, PDF labels, and handover manifests from SQL Server into WORM storage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			v2Handle, v2Store, blobs, err := openArchiveTargets(cmd.Context(), cfg.Storage.SQLite)
			if err != nil {
				return err
			}
			defer func() { _ = v2Handle.Close() }()

			srcDB, err := openArchiveSourceMSSQL(cmd.Context(), f, cfg.Storage.MSSQL)
			if err != nil {
				return err
			}
			defer func() { _ = srcDB.Close() }()

			impCtx, cancel := context.WithTimeout(cmd.Context(), archiveCommandTimeout)
			defer cancel()
			rep, err := v2.ImportCarrierArchiveFromSQL(impCtx, srcDB, v2Store, blobs, f.tables, logger)
			if err != nil {
				return fmt.Errorf("import carrier archive: %w", err)
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(rep); err != nil {
				return fmt.Errorf("encode report: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&f.host, "host", "", "Source SQL Server hostname (defaults to storage.mssql.host)")
	cmd.Flags().IntVar(&f.port, "port", 0, "Source SQL Server TCP port (defaults to storage.mssql.port)")
	cmd.Flags().StringVar(&f.database, "database", "", "Source carrier-archive database name (required)")
	cmd.Flags().StringVar(&f.principal, "principal", "", "Kerberos principal (optional; uses active ccache when keytab is omitted)")
	cmd.Flags().StringVar(&f.realm, "realm", "", "Kerberos realm (defaults to storage.mssql.realm)")
	cmd.Flags().StringVar(&f.keytab, "keytab", "", "Optional Kerberos keytab path (omit to use ambient ccache)")
	cmd.Flags().StringVar(&f.krb5Conf, "krb5-conf", "", "krb5.conf path (defaults to storage.mssql.krb5_conf_path)")
	cmd.Flags().StringVar(&f.tlsCertSHA256, "tls-cert-sha256", "", "Optional SHA-256 leaf TLS cert pin (defaults to storage.mssql.tls_cert_sha256)")
	cmd.Flags().BoolVar(&f.trustServerCert, "trust-server-cert", false, "Allow untrusted SQL Server certificate for one-time migration import")
	cmd.Flags().StringVar(&f.tables.Shipments, "shipment-table", "Archive_Shipment", "Source shipments table name")
	cmd.Flags().StringVar(&f.tables.Packages, "package-table", "Archive_Package", "Source packages table name")
	cmd.Flags().StringVar(&f.tables.Documents, "document-table", "Archive_Document", "Source label documents table name")
	cmd.Flags().StringVar(&f.tables.Closings, "closing-table", "ShipmentClosing", "Source end-of-day closing table name")
	cmd.Flags().StringVar(&f.tables.ClosingDocs, "closing-doc-table", "ShipmentClosingDocument", "Source end-of-day closing documents table name")
	return cmd
}

func newArchiveVerifyCommand(_ *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Verify SHA-256 integrity of every WORM blob indexed in okuri.db",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			v2Handle, v2Store, blobs, err := openArchiveTargets(cmd.Context(), cfg.Storage.SQLite)
			if err != nil {
				return err
			}
			defer func() { _ = v2Handle.Close() }()

			rep, err := v2Store.VerifyAllBlobs(cmd.Context(), blobs)
			if err != nil {
				return fmt.Errorf("verify archive blobs: %w", err)
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(rep); err != nil {
				return fmt.Errorf("encode verify report: %w", err)
			}
			if !rep.Valid {
				return errors.New("WORM blob SHA-256 verification failed")
			}
			return nil
		},
	}
}

func resolveBlobDir(sq config.SQLiteConfig) string {
	if d := strings.TrimSpace(sq.BlobDir); d != "" {
		return d
	}
	base := strings.TrimSpace(sq.V2Path)
	if base == "" {
		base = strings.TrimSpace(sq.Path)
	}
	if base == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(base), "blobs")
}

func openArchiveTargets(ctx context.Context, sq config.SQLiteConfig) (*db.Handle, *v2.Store, *v2.BlobStore, error) {
	v2Path := strings.TrimSpace(sq.V2Path)
	if v2Path == "" {
		return nil, nil, nil, errors.New("storage.sqlite.v2_path is required for archive operations")
	}
	v2Cfg := sq
	v2Cfg.Path = v2Path
	h, err := db.OpenSQLite(ctx, v2Cfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open native sqlite: %w", err)
	}
	if initErr := v2.InitSchema(ctx, h); initErr != nil {
		_ = h.Close()
		return nil, nil, nil, fmt.Errorf("init native schema: %w", initErr)
	}
	st := v2.NewStore(h)
	blobs, err := v2.NewBlobStore(resolveBlobDir(sq), st)
	if err != nil {
		_ = h.Close()
		return nil, nil, nil, fmt.Errorf("init WORM blob store: %w", err)
	}
	return h, st, blobs, nil
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func buildArchiveMSSQLDSN(f archiveSQLFlags, fallback config.MSSQLConfig) (string, string, error) {
	host := firstNonEmptyStr(f.host, fallback.Host)
	port := f.port
	if port <= 0 {
		port = fallback.Port
	}
	if port <= 0 {
		port = config.DefaultMSSQLPort
	}
	database := strings.TrimSpace(f.database)
	if host == "" || database == "" {
		return "", "", errors.New("--host and --database are required")
	}
	q := url.Values{}
	q.Set("database", database)
	q.Set("app name", "okuri-archive-import")
	q.Set("encrypt", "true")
	q.Set("authenticator", "krb5")
	if realm := firstNonEmptyStr(f.realm, fallback.Realm); realm != "" {
		q.Set("krb5-realm", realm)
	}
	if krb5Conf := firstNonEmptyStr(f.krb5Conf, fallback.Krb5ConfPath); krb5Conf != "" {
		q.Set("krb5-configfile", krb5Conf)
	}
	if kt := strings.TrimSpace(f.keytab); kt != "" {
		q.Set("krb5-keytabfile", kt)
	}
	q.Set("TrustServerCertificate", strconv.FormatBool(f.trustServerCert))

	var userInfo *url.Userinfo
	if p := strings.TrimSpace(f.principal); p != "" {
		userInfo = url.User(p)
	}
	u := url.URL{
		Scheme:   "sqlserver",
		User:     userInfo,
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		RawQuery: q.Encode(),
	}
	pin := ""
	if !f.trustServerCert {
		pin = firstNonEmptyStr(f.tlsCertSHA256, fallback.TLSCertSHA256)
	}
	return u.String(), pin, nil
}

func openArchiveSourceMSSQL(ctx context.Context, f archiveSQLFlags, fallback config.MSSQLConfig) (*sql.DB, error) {
	dsn, pin, err := buildArchiveMSSQLDSN(f, fallback)
	if err != nil {
		return nil, err
	}
	sqldb, err := openArchiveSQLPool(dsn, pin)
	if err != nil {
		return nil, err
	}
	sqldb.SetMaxOpenConns(archiveSourceMaxOpenDBs)
	sqldb.SetMaxIdleConns(1)
	if pErr := sqldb.PingContext(ctx); pErr != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("ping archive mssql: %w", pErr)
	}
	return sqldb, nil
}

func openArchiveSQLPool(dsn, pin string) (*sql.DB, error) {
	if pin == "" {
		sqldb, err := sql.Open("sqlserver", dsn)
		if err != nil {
			return nil, fmt.Errorf("open archive mssql: %w", err)
		}
		return sqldb, nil
	}
	parsed, err := msdsn.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse archive mssql dsn: %w", err)
	}
	tlsCfg, err := db.BuildPinnedTLSConfig(pin)
	if err != nil {
		return nil, fmt.Errorf("build archive tls pin: %w", err)
	}
	parsed.TLSConfig = tlsCfg
	parsed.Encryption = msdsn.EncryptionRequired
	return sql.OpenDB(mssql.NewConnectorConfig(parsed)), nil
}
