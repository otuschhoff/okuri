// Command okuri is the single-binary dispatch, packing, carrier-bridge, and
// shipping-document web service.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/migrate"
)

var version = "0.1.0-dev"

const (
	exitCodeOK      = 0
	exitCodeError   = 1
	exitCodePanic   = 2
	dbVerifyTimeout = 10 * time.Second
)

type cliError string

func (e cliError) Error() string {
	return string(e)
}

const errNotImplemented cliError = "subcommand not yet wired (pending later implementation phase)"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	code := exitCodeOK
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				logger.ErrorContext(
					context.Background(),
					"unhandled panic recovered at CLI boundary",
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				code = exitCodePanic
			}
		}()

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		cmd := newRootCommand(logger, stdout)
		cmd.SetOut(stdout)
		cmd.SetErr(stderr)
		cmd.SetArgs(args)

		if err := cmd.ExecuteContext(ctx); err != nil {
			if !errors.Is(err, context.Canceled) {
				logger.ErrorContext(ctx, "command failed", "error", err.Error())
			}
			code = exitCodeError
		}
	}()
	return code
}

func newRootCommand(logger *slog.Logger, stdout io.Writer) *cobra.Command {
	var cfgPath string

	root := &cobra.Command{
		Use:           "okuri",
		Short:         "Clean-room dispatch, packing, carrier-bridge, and shipping-document service",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVarP(&cfgPath, "config", "c", "config.yaml", "Path to YAML configuration file")

	root.AddCommand(
		newVersionCommand(stdout),
		newVerifyConfigCommand(logger, &cfgPath),
		newVerifyDBCommand(logger, &cfgPath),
		newPendingCommand("serve", "Start the okuri HTTP server and embedded web UI"),
		newPendingCommand("healthcheck", "Probe okuri readiness"),
		newMigrateCommand(logger, &cfgPath),
	)
	return root
}

func newVersionCommand(stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print okuri version information",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if _, err := fmt.Fprintf(stdout, "okuri %s\n", version); err != nil {
				return fmt.Errorf("write version: %w", err)
			}
			return nil
		},
	}
}

func newVerifyConfigCommand(logger *slog.Logger, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "verify-config",
		Short: "Load and validate a YAML configuration file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			logger.InfoContext(
				cmd.Context(),
				"configuration valid",
				"storage_mode", string(cfg.Storage.Mode),
				"oidc_enabled", cfg.Auth.OIDC.Enabled,
				"spnego_enabled", cfg.Auth.SPNEGO.Enabled,
				"carrier_mode", string(cfg.CarrierBridge.Mode),
			)
			return nil
		},
	}
}

func newVerifyDBCommand(logger *slog.Logger, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "verify-db",
		Short: "Verify configured SQLite and/or Kerberos/TLS SQL Server connectivity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			probeCtx, cancel := context.WithTimeout(cmd.Context(), dbVerifyTimeout)
			defer cancel()

			switch cfg.Storage.Mode {
			case config.StorageModeSQLite:
				return probeSQLiteHandle(probeCtx, logger, cfg.Storage.SQLite)
			case config.StorageModeMSSQL:
				return probeMSSQLHandle(probeCtx, logger, cfg.Storage.MSSQL, cfg.Server.DevMode)
			case config.StorageModeMSSQLSync:
				if mErr := probeMSSQLHandle(probeCtx, logger, cfg.Storage.MSSQL, cfg.Server.DevMode); mErr != nil {
					return mErr
				}
				return probeSQLiteHandle(probeCtx, logger, cfg.Storage.SQLite)
			default:
				return fmt.Errorf("%w: unsupported storage.mode %q", config.ErrInvalidConfig, cfg.Storage.Mode)
			}
		},
	}
}

func probeSQLiteHandle(ctx context.Context, logger *slog.Logger, cfg config.SQLiteConfig) error {
	h, err := db.OpenSQLite(ctx, cfg)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	defer func() { _ = h.Close() }()
	st := db.Ping(ctx, h, dbVerifyTimeout)
	if !st.Healthy {
		return fmt.Errorf("sqlite readiness probe failed: %s", st.Error)
	}
	logger.InfoContext(ctx, "database verified", "dialect", string(st.Dialect), "latency_ms", st.Latency.Milliseconds())
	return nil
}

func probeMSSQLHandle(ctx context.Context, logger *slog.Logger, cfg config.MSSQLConfig, devMode bool) error {
	h, err := db.OpenMSSQL(ctx, cfg, devMode)
	if err != nil {
		return fmt.Errorf("open mssql: %w", err)
	}
	defer func() { _ = h.Close() }()
	st := db.Ping(ctx, h, dbVerifyTimeout)
	if !st.Healthy {
		return fmt.Errorf("mssql readiness probe failed: %s", st.Error)
	}
	logger.InfoContext(ctx, "database verified", "dialect", string(st.Dialect), "latency_ms", st.Latency.Milliseconds())
	return nil
}

func newMigrateCommand(logger *slog.Logger, cfgPath *string) *cobra.Command {
	migrateCmd := &cobra.Command{
		Use:   "migrate",
		Short: "Manage online MSSQL to pure-Go SQLite migration and hot backups",
	}
	var backupOut string
	backupCmd := &cobra.Command{
		Use:   "backup",
		Short: "Create an online SQLite hot backup via VACUUM INTO",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			h, err := db.OpenSQLite(cmd.Context(), cfg.Storage.SQLite)
			if err != nil {
				return fmt.Errorf("open sqlite: %w", err)
			}
			defer func() { _ = h.Close() }()
			if err := db.HotBackup(cmd.Context(), h, backupOut); err != nil {
				return fmt.Errorf("hot backup: %w", err)
			}
			logger.InfoContext(cmd.Context(), "sqlite hot backup created", "path", backupOut)
			return nil
		},
	}
	backupCmd.Flags().StringVarP(&backupOut, "out", "o", "", "Destination path for VACUUM INTO backup file")

	var cutoverBackupOut string
	cutoverCmd := newMigratePairCommand("cutover", "Run final verification, backup, and prepare pure SQLite cutover", logger, cfgPath, func(ctx context.Context, s *migrate.Syncer) error {
		res, err := migrate.Cutover(ctx, s, migrate.CutoverOptions{BackupPath: cutoverBackupOut})
		if err != nil {
			return fmt.Errorf("migrate cutover: %w", err)
		}
		logger.InfoContext(ctx, "migration cutover verified", "tables", len(res.Verify.Tables))
		return nil
	})
	cutoverCmd.Flags().StringVar(&cutoverBackupOut, "backup-out", "", "Optional pre-cutover VACUUM INTO backup path")

	migrateCmd.AddCommand(
		newMigratePairCommand("init", "Introspect source schema and initialize local SQLite database", logger, cfgPath, func(ctx context.Context, s *migrate.Syncer) error {
			tables, err := s.Init(ctx)
			if err != nil {
				return fmt.Errorf("migrate init: %w", err)
			}
			logger.InfoContext(ctx, "migration target initialized", "tables", len(tables))
			return nil
		}),
		newMigratePairCommand("sync", "Run resumable bulk copy and incremental delta sync", logger, cfgPath, func(ctx context.Context, s *migrate.Syncer) error {
			results, err := s.SyncAll(ctx)
			if err != nil {
				return fmt.Errorf("migrate sync: %w", err)
			}
			logger.InfoContext(ctx, "migration sync completed", "tables", len(results))
			return nil
		}),
		newMigratePairCommand("verify", "Compare row counts and streaming SHA-256 checksums across all tables", logger, cfgPath, func(ctx context.Context, s *migrate.Syncer) error {
			tables, err := migrate.IntrospectSchema(ctx, s.Source())
			if err != nil {
				return fmt.Errorf("introspect source: %w", err)
			}
			report, err := migrate.VerifyAll(ctx, s.Source(), s.Target(), tables)
			if err != nil {
				return fmt.Errorf("verify all: %w", err)
			}
			logger.InfoContext(ctx, "migration verification complete", "all_matched", report.AllMatched, "tables", len(report.Tables))
			if !report.AllMatched {
				return migrate.ErrVerificationFailed
			}
			return nil
		}),
		cutoverCmd,
		backupCmd,
	)
	return migrateCmd
}

func newMigratePairCommand(
	use string,
	short string,
	_ *slog.Logger,
	cfgPath *string,
	fn func(ctx context.Context, s *migrate.Syncer) error,
) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			if cfg.Storage.Mode != config.StorageModeMSSQLSync {
				return fmt.Errorf("%w: migrate %s requires storage.mode=mssql+sync", config.ErrInvalidConfig, use)
			}
			src, err := db.OpenMSSQL(cmd.Context(), cfg.Storage.MSSQL, cfg.Server.DevMode)
			if err != nil {
				return fmt.Errorf("open mssql source: %w", err)
			}
			defer func() { _ = src.Close() }()
			dst, err := db.OpenSQLite(cmd.Context(), cfg.Storage.SQLite)
			if err != nil {
				return fmt.Errorf("open sqlite target: %w", err)
			}
			defer func() { _ = dst.Close() }()
			return fn(cmd.Context(), migrate.NewSyncer(src, dst, migrate.DefaultBatchSize))
		},
	}
}

func newPendingCommand(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(_ *cobra.Command, _ []string) error {
			return fmt.Errorf("%s: %w", use, errNotImplemented)
		},
	}
}
