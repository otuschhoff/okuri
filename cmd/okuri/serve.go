package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/spf13/cobra"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/jobs"
	"github.com/otuschhoff/okuri/migrate"
	"github.com/otuschhoff/okuri/reports"
	"github.com/otuschhoff/okuri/search"
	"github.com/otuschhoff/okuri/store"
	"github.com/otuschhoff/okuri/telemetry"
	v2 "github.com/otuschhoff/okuri/v2"
	"github.com/otuschhoff/okuri/web"
)

const (
	healthcheckTimeout       = 5 * time.Second
	maxHealthcheckDrainBytes = 4096
	sqliteCheckpointInterval = time.Hour
	sqliteBackupInterval     = 24 * time.Hour
	ftsRefreshInterval       = 5 * time.Minute
	dirSyncInterval          = 6 * time.Hour
	dirSyncTimeout           = 2 * time.Minute
	defaultSSEClients        = 128
	defaultSSEBuffer         = 32
)

func newServeCommand(logger *slog.Logger, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Start the okuri HTTP server and embedded web UI",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			return runServer(cmd.Context(), cfg, logger)
		},
	}
}

func runServer(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	// Disable pdfcpu's default $HOME/.config/pdfcpu directory once at server startup
	// (strictly before request goroutines start) so ZUGFeRD PDF/A-3 packaging works
	// cleanly under hardened read-only systemd units (ProtectHome=true / ProtectSystem=strict).
	pdfcpuapi.DisableConfigDir() //nolint:staticcheck // zugferd-go invokes pdfcpu internally without exposing ConfigurationModeStateless
	primary, syncTarget, closeDBs, err := openConfiguredStorage(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeDBs()

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout:  cfg.Auth.SessionIdleTTL,
		MaxLifetime:  cfg.Auth.SessionAbsTTL,
		MaxSessions:  cfg.Auth.MaxSessions,
		SecureCookie: !cfg.Server.DevMode,
	})

	authRes, err := initAuthHandlers(ctx, cfg, sessions, logger)
	if err != nil {
		return err
	}
	defer authRes.close()

	sched := jobs.NewScheduler(logger, time.Now)
	if rErr := registerSQLiteJobs(sched, primary, cfg.Storage.SQLite.BackupDir); rErr != nil {
		return rErr
	}
	if iErr := registerInfluxJob(sched, cfg.InfluxDB, primary); iErr != nil {
		return iErr
	}

	auditLogger := audit.NewLogger(logger)
	if cfg.Logging.Syslog.Enabled {
		syslogSink, sErr := audit.NewSyslogSink(ctx, audit.SyslogOptions{
			Network:  cfg.Logging.Syslog.Network,
			Address:  cfg.Logging.Syslog.Address,
			Tag:      cfg.Logging.Syslog.Tag,
			Facility: cfg.Logging.Syslog.Facility,
			Timeout:  cfg.Logging.Syslog.Timeout,
		})
		if sErr != nil {
			return fmt.Errorf("init syslog sink: %w", sErr)
		}
		defer func() { _ = syslogSink.Close() }()
		auditLogger = auditLogger.WithSyslog(syslogSink)
	}

	var syncer *migrate.Syncer
	if syncTarget != nil {
		syncer = migrate.NewSyncer(primary, syncTarget, migrate.DefaultBatchSize)
	}

	searchIdx, err := initSearchIndex(ctx, primary, syncTarget, sched, logger)
	if err != nil {
		return err
	}

	v2Store, v2Projector, closeV2, err := initV2Database(ctx, cfg.Storage.SQLite, primary, sched, logger)
	if err != nil {
		return err
	}
	defer closeV2()

	blobStore, err := initOptionalBlobStore(cfg.Storage.SQLite, v2Store)
	if err != nil {
		return err
	}
	wireAuditLedger(auditLogger, v2Store, logger)

	initialTrackingSync, err := registerTrackingSyncJob(sched, cfg, v2Store, logger)
	if err != nil {
		return fmt.Errorf("register tracking sync job: %w", err)
	}
	var dirInterface auth.DirectoryResolver
	if authRes.dirResolver != nil {
		dirInterface = authRes.dirResolver
	}
	initialDirSync, err := registerDirectorySyncJob(sched, v2Store, dirInterface, logger)
	if err != nil {
		return fmt.Errorf("register directory sync job: %w", err)
	}

	sseHub := web.NewSSEHub(defaultSSEClients, defaultSSEBuffer)
	carrier := buildCarrierBridge(ctx, cfg.CarrierBridge, sseHub, logger)
	defer carrier.stop()

	srv := web.NewServer(web.Dependencies{
		Config:               cfg,
		DB:                   primary,
		CarrierProvider:      carrier.provider,
		CarrierModeProviders: carrier.modeProviders,
		CarrierQueue:         carrier.queue,
		SOAPAdapter:          carrier.soap,
		PDFRenderer:          reports.NewPDFRenderer(reports.PDFRendererOptions{}),
		Syncer:               syncer,
		Search:               searchIdx,
		V2Store:              v2Store,
		V2Projector:          v2Projector,
		BlobStore:            blobStore,
		Scheduler:            sched,
		Sessions:             sessions,
		OIDC:                 authRes.oidc,
		SPNEGO:               authRes.spnego,
		KeytabRotator:        authRes.rotator,
		ReloadKeytab:         authRes.reloadKeytab,
		Directory:            dirInterface,
		SSE:                  sseHub,
		Audit:                auditLogger,
		Logger:               logger,
	})

	stopWorkers := startBackgroundWorkers(ctx, sched, v2Projector, searchIdx, initialTrackingSync, initialDirSync, logger)
	defer stopWorkers()

	logger.InfoContext(ctx, "starting okuri server", "listen_addr", cfg.Server.ListenAddr, "storage_mode", string(cfg.Storage.Mode))
	if err := srv.ListenAndServe(ctx); err != nil {
		return fmt.Errorf("serve http: %w", err)
	}
	return nil
}

func initOptionalBlobStore(sq config.SQLiteConfig, st *v2.Store) (*v2.BlobStore, error) {
	if st == nil {
		return nil, nil //nolint:nilnil // BlobStore disabled when native v2 database is unconfigured.
	}
	bDir := resolveBlobDir(sq)
	if bDir == "" {
		return nil, nil //nolint:nilnil // BlobStore disabled when no storage directory is configured.
	}
	bs, err := v2.NewBlobStore(bDir, st)
	if err != nil {
		return nil, fmt.Errorf("init WORM blob store: %w", err)
	}
	return bs, nil
}

func wireAuditLedger(auditLogger *audit.Logger, v2Store *v2.Store, logger *slog.Logger) {
	if v2Store == nil {
		return
	}
	auditLogger.WithLedger(func(aCtx context.Context, ev audit.Event, ts time.Time) {
		if _, lErr := v2Store.AppendAuditEvent(aCtx, v2.AuditLedgerEntry{
			TimestampUTC: ts.UTC().Format(time.RFC3339Nano),
			Actor:        ev.Actor,
			Role:         ev.Role,
			Action:       ev.Action,
			Resource:     ev.Resource,
			ResourceID:   ev.ResourceID,
			Outcome:      ev.Outcome,
			Detail:       ev.Detail,
		}); lErr != nil {
			logger.WarnContext(aCtx, "append GoBD audit ledger failed", "error", lErr.Error())
		}
	})
}

func registerDirectorySyncJob(
	sched *jobs.Scheduler,
	v2Store *v2.Store,
	resolver auth.DirectoryResolver,
	logger *slog.Logger,
) (func(context.Context), error) {
	if v2Store == nil || resolver == nil {
		return nil, nil //nolint:nilnil // Directory sync disabled when AD resolver or v2 store is unconfigured.
	}
	runOnce := func(ctx context.Context) error {
		sum, err := web.SyncAgentDirectory(ctx, v2Store, resolver, logger)
		if err != nil {
			return fmt.Errorf("sync agent directory: %w", err)
		}
		logger.InfoContext(ctx, "agent AD/Entra directory sync completed",
			"total", sum.TotalAgents, "matched", sum.Matched, "unmatched", sum.Unmatched, "skipped_manual", sum.Skipped)
		return nil
	}
	if err := sched.Register(jobs.Job{
		Name:     "agent-directory-sync",
		Interval: dirSyncInterval,
		Timeout:  dirSyncTimeout,
		Fn:       runOnce,
	}); err != nil {
		return nil, fmt.Errorf("register agent-directory-sync job: %w", err)
	}
	return func(ctx context.Context) {
		if err := runOnce(ctx); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "initial agent directory sync failed", "error", err.Error())
		}
	}, nil
}

func startBackgroundWorkers(
	ctx context.Context,
	sched *jobs.Scheduler,
	v2Projector *v2.Projector,
	searchIdx *search.Index,
	initialTrackingSync func(context.Context),
	initialDirSync func(context.Context),
	logger *slog.Logger,
) func() {
	schedCtx, cancelSched := context.WithCancel(ctx)
	schedDone := make(chan struct{})
	go func() {
		defer close(schedDone)
		defer func() {
			if rec := recover(); rec != nil {
				logger.ErrorContext(schedCtx, "background startup goroutine panic recovered", "panic", rec, "stack", string(debug.Stack()))
			}
		}()
		if v2Projector != nil {
			if _, pErr := v2Projector.Project(schedCtx); pErr != nil && schedCtx.Err() == nil {
				logger.WarnContext(schedCtx, "initial v2 projection failed", "error", pErr.Error())
			}
		}
		if searchIdx != nil {
			if _, rErr := searchIdx.Rebuild(schedCtx); rErr != nil && schedCtx.Err() == nil {
				logger.WarnContext(schedCtx, "initial fts5 search build failed", "error", rErr.Error())
			}
		}
		if initialTrackingSync != nil {
			go initialTrackingSync(schedCtx)
		}
		if initialDirSync != nil {
			go initialDirSync(schedCtx)
		}
		sched.Start(schedCtx)
	}()
	return func() {
		cancelSched()
		<-schedDone
		sched.Wait()
	}
}

type authWiring struct {
	oidc         *auth.OIDCHandler
	spnego       *auth.SPNEGOHandler
	dirResolver  *auth.ADGroupAuthorizer
	rotator      auth.KeytabRotator
	reloadKeytab func() error
	close        func()
}

func buildKeytabRotationOptions(kr config.KeytabRotationConfig) auth.KeytabRotationOptions {
	return auth.KeytabRotationOptions{
		Enabled:             kr.Enabled,
		Principal:           kr.Principal,
		Interval:            kr.Interval,
		Background:          true,
		PasswordLength:      kr.PasswordLength,
		RetainPreviousKVNOs: kr.RetainPreviousKVNOs,
		DropPreviousKVNOs:   kr.DropPreviousKVNOs,
		AdditionalSPNs:      kr.AdditionalSPNs,
	}
}

func initOIDCHandler(cfg config.Config, sessions *auth.SessionStore) *auth.OIDCHandler {
	if !cfg.Auth.OIDC.Enabled {
		return nil
	}
	issuer := fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", cfg.Auth.OIDC.TenantID)
	secret := ""
	if cfg.Auth.OIDC.ClientSecretEnv != "" {
		secret = os.Getenv(cfg.Auth.OIDC.ClientSecretEnv)
	}
	return auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:      issuer,
		ClientID:       cfg.Auth.OIDC.ClientID,
		ClientSecret:   secret,
		RedirectURL:    cfg.Auth.OIDC.RedirectURL,
		ViewerGroups:   cfg.Auth.OIDC.ViewerGroups,
		OperatorGroups: cfg.Auth.OIDC.OperatorGroups,
		AdminGroups:    cfg.Auth.OIDC.AdminGroups,
		SecureCookie:   !cfg.Server.DevMode,
	}, sessions)
}

func initSPNEGOHandlers(
	ctx context.Context,
	cfg config.Config,
	sessions *auth.SessionStore,
	kr config.KeytabRotationConfig,
	rotOpts auth.KeytabRotationOptions,
	shareRotation bool,
) (*auth.SPNEGOHandler, *auth.ADGroupAuthorizer, func() error, func(), error) {
	verifier, err := auth.NewKeytabNegotiateVerifier(cfg.Auth.SPNEGO.KeytabPath, cfg.Auth.SPNEGO.ServicePrincipal)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("init spnego verifier: %w", err)
	}
	adDomain := strings.TrimSpace(cfg.Auth.SPNEGO.Domain)
	if adDomain == "" {
		adDomain = strings.TrimSpace(cfg.Storage.MSSQL.Realm)
	}
	authorizerOpts := auth.ADGroupAuthorizerOptions{
		Domain:         adDomain,
		KeytabFile:     cfg.Auth.SPNEGO.KeytabPath,
		Principal:      kr.Principal,
		AdminGroups:    cfg.Auth.SPNEGO.AdminGroups,
		OperatorGroups: cfg.Auth.SPNEGO.OperatorGroups,
		ViewerGroups:   cfg.Auth.SPNEGO.ViewerGroups,
	}
	if shareRotation {
		authorizerOpts.Rotation = rotOpts
	}
	authorizer, err := auth.NewADGroupAuthorizer(authorizerOpts)
	if err != nil {
		_ = verifier.Close()
		return nil, nil, nil, nil, fmt.Errorf("init spnego authorizer: %w", err)
	}
	cleanup := func() {
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), config.DefaultShutdownTimeout)
		defer cancel()
		_ = authorizer.Close(shutCtx)
		_ = verifier.Close()
	}
	return auth.NewSPNEGOHandler(verifier, authorizer, sessions, time.Now), authorizer, verifier.Reload, cleanup, nil
}

func initAuthHandlers(
	ctx context.Context,
	cfg config.Config,
	sessions *auth.SessionStore,
	logger *slog.Logger,
) (authWiring, error) {
	var cleanups []func()
	closeAll := func() {
		for _, fn := range slices.Backward(cleanups) {
			fn()
		}
	}

	res := authWiring{oidc: initOIDCHandler(cfg, sessions)}
	kr := cfg.EffectiveKeytabRotation()
	rotOpts := buildKeytabRotationOptions(kr)
	spnegoSharesRotation := cfg.Auth.SPNEGO.Enabled &&
		kr.Enabled &&
		strings.TrimSpace(cfg.Auth.SPNEGO.KeytabPath) == kr.KeytabPath

	if cfg.Auth.SPNEGO.Enabled {
		spnegoH, authorizer, reloadFn, spnegoClose, err := initSPNEGOHandlers(ctx, cfg, sessions, kr, rotOpts, spnegoSharesRotation)
		if err != nil {
			closeAll()
			return authWiring{}, err
		}
		cleanups = append(cleanups, spnegoClose)
		res.spnego = spnegoH
		res.dirResolver = authorizer
		res.reloadKeytab = reloadFn
		if spnegoSharesRotation {
			res.rotator = authorizer
		}
	}

	if kr.Enabled && res.rotator == nil {
		standalone, err := auth.NewStandaloneKeytabRotator(kr.Domain, kr.KeytabPath, rotOpts)
		if err != nil {
			closeAll()
			return authWiring{}, fmt.Errorf("init standalone keytab rotator: %w", err)
		}
		cleanups = append(cleanups, func() {
			shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), config.DefaultShutdownTimeout)
			defer cancel()
			_ = standalone.Close(shutCtx)
		})
		res.rotator = standalone
	}

	if res.rotator != nil {
		if err := res.rotator.StartPasswordRotation(); err != nil {
			closeAll()
			return authWiring{}, fmt.Errorf("start background keytab rotation: %w", err)
		}
		if logger != nil {
			st := res.rotator.RotationStatus()
			logger.InfoContext(ctx, "adkit automatic principal password/keytab rotation started",
				"principal", kr.Principal,
				"domain", kr.Domain,
				"keytab_path", kr.KeytabPath,
				"interval", st.Interval.String(),
				"additional_spns", kr.AdditionalSPNs,
			)
		}
	}

	res.close = closeAll
	return res, nil
}

func initV2Database(
	ctx context.Context,
	sqliteCfg config.SQLiteConfig,
	primary *db.Handle,
	sched *jobs.Scheduler,
	logger *slog.Logger,
) (*v2.Store, *v2.Projector, func(), error) {
	v2Path := strings.TrimSpace(sqliteCfg.V2Path)
	if v2Path == "" {
		return nil, nil, func() {}, nil
	}
	v2Cfg := sqliteCfg
	v2Cfg.Path = v2Path
	v2Handle, err := db.OpenSQLite(ctx, v2Cfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open v2 sqlite: %w", err)
	}
	if sErr := v2.InitSchema(ctx, v2Handle); sErr != nil {
		_ = v2Handle.Close()
		return nil, nil, nil, fmt.Errorf("init v2 schema: %w", sErr)
	}
	proj, err := v2.NewProjector(primary, v2Handle, logger)
	if err != nil {
		_ = v2Handle.Close()
		return nil, nil, nil, fmt.Errorf("init v2 projector: %w", err)
	}
	if rErr := sched.Register(proj.NewRefreshJob(ftsRefreshInterval)); rErr != nil {
		_ = v2Handle.Close()
		return nil, nil, nil, fmt.Errorf("register v2 projection job: %w", rErr)
	}
	v2Store := v2.NewStore(v2Handle)
	if rErr := registerV2MaintenanceJobs(sched, v2Handle, v2Store, sqliteCfg.BackupDir, logger); rErr != nil {
		_ = v2Handle.Close()
		return nil, nil, nil, rErr
	}
	return v2Store, proj, func() { _ = v2Handle.Close() }, nil
}

func registerV2MaintenanceJobs(
	sched *jobs.Scheduler,
	v2Handle *db.Handle,
	v2Store *v2.Store,
	backupDir string,
	logger *slog.Logger,
) error {
	if backupDir != "" {
		backupJob := jobs.NewSQLiteBackupJob(v2Handle, backupDir, sqliteBackupInterval)
		backupJob.Name = "okuri-db-hot-backup"
		if err := sched.Register(backupJob); err != nil {
			return fmt.Errorf("register okuri.db hot backup job: %w", err)
		}
	}
	if err := sched.Register(jobs.Job{
		Name:     "gobd-audit-chain-verify",
		Interval: sqliteBackupInterval,
		Timeout:  time.Minute,
		Fn: func(ctx context.Context) error {
			rep, err := v2Store.VerifyAuditChain(ctx)
			if err != nil {
				return fmt.Errorf("verify GoBD audit chain: %w", err)
			}
			if !rep.Valid {
				logger.ErrorContext(ctx, "GoBD audit hash chain verification FAILED",
					"broken_at_id", rep.BrokenAtID, "reason", rep.Reason)
				return fmt.Errorf("GoBD audit chain broken at id %d: %s", rep.BrokenAtID, rep.Reason)
			}
			logger.InfoContext(ctx, "GoBD audit hash chain verified",
				"checked_events", rep.CheckedEvents, "head_hash", rep.HeadHash)
			return nil
		},
	}); err != nil {
		return fmt.Errorf("register audit chain verify job: %w", err)
	}
	return nil
}

func initSearchIndex(
	ctx context.Context,
	primary *db.Handle,
	syncTarget *db.Handle,
	sched *jobs.Scheduler,
	logger *slog.Logger,
) (*search.Index, error) {
	ftsDB := syncTarget
	if ftsDB == nil && primary.Dialect() == db.DialectSQLite {
		ftsDB = primary
	}
	if ftsDB == nil {
		return nil, nil //nolint:nilnil // FTS5 disabled when running pure mssql without local SQLite.
	}
	idx, err := search.NewIndex(primary, ftsDB, logger)
	if err != nil {
		return nil, fmt.Errorf("init fts5 search index: %w", err)
	}
	if err := idx.Init(ctx); err != nil {
		return nil, fmt.Errorf("init fts5 schema: %w", err)
	}
	if err := sched.Register(idx.NewRefreshJob(ftsRefreshInterval)); err != nil {
		return nil, fmt.Errorf("register fts5 refresh job: %w", err)
	}
	return idx, nil
}

func registerSQLiteJobs(sched *jobs.Scheduler, primary *db.Handle, backupDir string) error {
	if primary.Dialect() != db.DialectSQLite {
		return nil
	}
	if err := sched.Register(jobs.NewSQLiteCheckpointJob(primary, sqliteCheckpointInterval)); err != nil {
		return fmt.Errorf("register checkpoint job: %w", err)
	}
	if backupDir == "" {
		return nil
	}
	if err := sched.Register(jobs.NewSQLiteBackupJob(primary, backupDir, sqliteBackupInterval)); err != nil {
		return fmt.Errorf("register backup job: %w", err)
	}
	return nil
}

func registerInfluxJob(sched *jobs.Scheduler, cfg config.InfluxDBConfig, primary *db.Handle) error {
	if !cfg.Enabled {
		return nil
	}
	token := ""
	if strings.TrimSpace(cfg.TokenEnv) != "" {
		token = os.Getenv(strings.TrimSpace(cfg.TokenEnv))
	}
	sender, err := telemetry.NewInfluxSender(cfg, token, nil)
	if err != nil {
		return fmt.Errorf("init influxdb sender: %w", err)
	}
	host, _ := os.Hostname()
	if err := sched.Register(telemetry.NewInfluxJob(sender, cfg.MeasurementPrefix, host, cfg.Interval, primary, sched)); err != nil {
		return fmt.Errorf("register influxdb metrics job: %w", err)
	}
	return nil
}

type carrierWiring struct {
	provider      carrierbridge.CarrierProvider
	modeProviders map[config.CarrierMode]carrierbridge.CarrierProvider
	queue         *carrierbridge.WorkerQueue
	soap          *carrierbridge.SOAPAdapter
	stop          func()
}

func buildCarrierBridge(
	ctx context.Context,
	cfg config.CarrierBridgeConfig,
	sink carrierbridge.EventSink,
	logger *slog.Logger,
) carrierWiring {
	noop := func() {}
	hasSOAP := strings.TrimSpace(cfg.SOAPEndpoint) != ""
	hasNative := len(cfg.EnabledNative) > 0
	if cfg.Mode == config.CarrierModeDisabled && !hasSOAP && !hasNative {
		return carrierWiring{stop: noop}
	}

	httpClient := &http.Client{
		Timeout: cfg.Timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}

	const carrierModeCount = 2
	modeProviders := make(map[config.CarrierMode]carrierbridge.CarrierProvider, carrierModeCount)
	var soapAdapter *carrierbridge.SOAPAdapter
	if hasSOAP || cfg.Mode == config.CarrierModeSOAP {
		soapAdapter = carrierbridge.NewSOAPAdapter(carrierbridge.SOAPAdapterOptions{
			Endpoint:   cfg.SOAPEndpoint,
			ArchiveDir: cfg.ArchiveDir,
			PDFRootDir: cfg.PDFRootDir,
			HTTPClient: httpClient,
		})
		modeProviders[config.CarrierModeSOAP] = soapAdapter
	}
	if hasNative || cfg.Mode == config.CarrierModeNative {
		providers := make(map[string]carrierbridge.CarrierProvider, len(cfg.EnabledNative))
		for _, name := range cfg.EnabledNative {
			key := strings.ToUpper(strings.TrimSpace(name))
			opts := nativeOptsFromEnv(key, httpClient)
			switch key {
			case "DHL":
				providers[key] = carrierbridge.NewDHLProvider(opts)
			case "FEDEX":
				providers[key] = carrierbridge.NewFedExProvider(opts)
			case "UPS":
				providers[key] = carrierbridge.NewUPSProvider(opts)
			}
		}
		modeProviders[config.CarrierModeNative] = carrierbridge.NewRouter(providers)
	}

	provider := modeProviders[cfg.Mode]
	queue := carrierbridge.NewWorkerQueue(carrierbridge.QueueOptions{
		Workers:    cfg.Workers,
		QueueSize:  cfg.QueueSize,
		JobTimeout: cfg.Timeout,
		Sink:       sink,
		Logger:     logger,
	})
	stop := func() {
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), config.DefaultShutdownTimeout)
		defer cancel()
		if err := queue.Shutdown(shutCtx); err != nil && logger != nil {
			logger.WarnContext(shutCtx, "carrier worker queue shutdown incomplete", "error", err.Error())
		}
	}
	return carrierWiring{
		provider:      provider,
		modeProviders: modeProviders,
		queue:         queue,
		soap:          soapAdapter,
		stop:          stop,
	}
}

func nativeOptsFromEnv(carrier string, client *http.Client) carrierbridge.NativeProviderOptions {
	prefix := "OKURI_" + carrier + "_"
	return carrierbridge.NativeProviderOptions{
		BaseURL:      os.Getenv(prefix + "BASE_URL"),
		TokenURL:     os.Getenv(prefix + "TOKEN_URL"),
		ClientID:     os.Getenv(prefix + "CLIENT_ID"),
		ClientSecret: os.Getenv(prefix + "CLIENT_SECRET"),
		AccountNo:    os.Getenv(prefix + "ACCOUNT_NO"),
		HTTPClient:   client,
	}
}

func openConfiguredStorage(ctx context.Context, cfg config.Config) (*db.Handle, *db.Handle, func(), error) {
	switch cfg.Storage.Mode {
	case config.StorageModeSQLite:
		h, err := db.OpenSQLite(ctx, cfg.Storage.SQLite)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open sqlite: %w", err)
		}
		if err := store.InitSQLiteSchema(ctx, h); err != nil {
			_ = h.Close()
			return nil, nil, nil, fmt.Errorf("init sqlite schema: %w", err)
		}
		return h, nil, func() { _ = h.Close() }, nil

	case config.StorageModeMSSQL:
		h, err := db.OpenMSSQL(ctx, cfg.Storage.MSSQL, cfg.Server.DevMode)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open mssql: %w", err)
		}
		return h, nil, func() { _ = h.Close() }, nil

	case config.StorageModeMSSQLSync:
		src, err := db.OpenMSSQL(ctx, cfg.Storage.MSSQL, cfg.Server.DevMode)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open mssql source: %w", err)
		}
		dst, err := db.OpenSQLite(ctx, cfg.Storage.SQLite)
		if err != nil {
			_ = src.Close()
			return nil, nil, nil, fmt.Errorf("open sqlite sync target: %w", err)
		}
		return src, dst, func() {
			_ = dst.Close()
			_ = src.Close()
		}, nil

	default:
		return nil, nil, nil, fmt.Errorf("%w: unsupported storage.mode %q", config.ErrInvalidConfig, cfg.Storage.Mode)
	}
}

func newHealthcheckCommand(logger *slog.Logger, cfgPath *string) *cobra.Command {
	var targetURL string
	cmd := &cobra.Command{
		Use:   "healthcheck",
		Short: "Probe okuri liveness endpoint (/healthz)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			probeURL := strings.TrimSpace(targetURL)
			if probeURL == "" {
				cfg, err := config.Load(*cfgPath)
				if err != nil {
					return fmt.Errorf("load config: %w", err)
				}
				scheme := "http"
				if strings.TrimSpace(cfg.Server.TLSCertFile) != "" {
					scheme = "https"
				}
				addr := cfg.Server.ListenAddr
				if strings.HasPrefix(addr, ":") {
					addr = "127.0.0.1" + addr
				}
				probeURL = fmt.Sprintf("%s://%s/healthz", scheme, addr)
			}

			probeCtx, cancel := context.WithTimeout(cmd.Context(), healthcheckTimeout)
			defer cancel()

			req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
			if err != nil {
				return fmt.Errorf("build healthcheck request: %w", err)
			}
			client := &http.Client{
				Timeout: healthcheckTimeout,
				Transport: &http.Transport{
					TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
				},
			}
			resp, err := client.Do(req)
			if err != nil {
				return fmt.Errorf("healthcheck request failed: %w", err)
			}
			defer func() {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxHealthcheckDrainBytes))
				_ = resp.Body.Close()
			}()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("healthcheck returned HTTP %d", resp.StatusCode)
			}
			logger.InfoContext(cmd.Context(), "healthcheck ok", "url", probeURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&targetURL, "url", "", "Override healthcheck URL (defaults to configured server.listen_addr/healthz)")
	return cmd
}
