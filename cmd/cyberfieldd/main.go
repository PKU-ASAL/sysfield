// Command cyberfieldd is the composition root: it loads configuration from
// the environment, opens the PostgreSQL pool, runs migrations, wires the
// concrete adapters behind the reconcile ports and the HTTP API, and runs the
// convergence loop on a ticker alongside the consumer-facing server.
//
// internal/core and internal/app never import adapters (guarded by
// tests/architecture/boundaries_test.go); this package is where the concrete
// pieces meet. It may import everything.
package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/serviceidentity"
	"github.com/pku-asal/cyberfield/internal/app/credentials"
	scenariorelease "github.com/pku-asal/cyberfield/internal/app/scenariorelease"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/archivedexport"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/adapter/httpapi"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/adapter/subnetinventory"
	"github.com/pku-asal/cyberfield/internal/adapter/sysbox"
	"github.com/pku-asal/cyberfield/internal/adapter/uaaa"
	"github.com/pku-asal/cyberfield/internal/adapter/wireguard"
	"github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/environmentcontrol"
	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/app/resourceusage"
	appscoring "github.com/pku-asal/cyberfield/internal/app/scoring"
)

// config is everything the process needs, read from the environment with
// plain os.Getenv — no config framework. Defaults keep a local run working
// against the compose stack in this repository.
type config struct {
	oauth                  uaaa.Config
	authMode               string
	authOrigin             string
	localAdminUsername     string
	localAdminPassword     string
	databaseURL            string
	sysboxURL              string
	sysboxAPIToken         string
	wireguardURL           string
	wireguardControlToken  string
	prometheusURL          string
	cyberfieldPublicURL    string
	masterKey              []byte // HMAC key shared by canary derivation, apply inputs, and verify-flag; empty is allowed for dev but means every derived canary shares one key
	applyTTL               time.Duration
	readyTTL               time.Duration
	rebuildBudget          int
	listenAddr             string
	reconcileInterval      time.Duration
	accessRecoveryInterval time.Duration
	reconcileWorkers       int
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "local-admin-reset" {
			fmt.Fprintln(os.Stderr, "usage: cyberfieldd [local-admin-reset]")
			os.Exit(2)
		}
		if err := runLocalAdminReset(); err != nil {
			fmt.Fprintln(os.Stderr, "cyberfieldd:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfieldd:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if err := wireguard.ValidateControlToken(cfg.wireguardControlToken); err != nil {
		return err
	}
	if len(cfg.masterKey) < 32 {
		return fmt.Errorf("CYBERFIELD_MASTER_KEY must be at least 32 bytes (generate with `openssl rand -hex 32`); got %d", len(cfg.masterKey))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sysboxClient, err := sysbox.NewClientWithToken(cfg.sysboxURL, cfg.sysboxAPIToken)
	if err != nil {
		return err
	}

	if err := verifyRuntimeAdmission(ctx, sysboxClient); err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, cfg.databaseURL)
	if err != nil {
		return fmt.Errorf("open postgres pool: %w", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}

	store := postgres.NewAssignmentRepository(pool, cfg.rebuildBudget).WithFlagKey(cfg.masterKey).WithSubnetExclusions(subnetinventory.ExcludedIndexes)

	identities := postgres.NewIdentityRepository(pool)
	scenarioStore := postgres.NewScenarioStore(pool)
	campaignStore := postgres.NewCampaignRepository(pool)
	campaignStateStore := campaignStore
	accessStore := postgres.NewAccessStore(pool)
	if cfg.authMode == "local" {
		if err := postgres.NewLocalAdminStore(pool).Bootstrap(ctx, cfg.localAdminUsername, cfg.localAdminPassword); err != nil {
			return fmt.Errorf("initialize local administrator: %w", err)
		}
	}

	// The sysbox client satisfies both the observer and actuator halves of the
	// loop; the store satisfies both AssignmentStore and EventAppender. The
	// scenario store and sysbox client together back the publish use case, the
	// scenario store plus the campaign store back the build use case, and the
	// access store plus the sysbox client back the access use case.
	loop := reconcile.NewLoop(store, sysboxClient, reconcile.ClockFunc(time.Now), cfg.masterKey)
	publisher := publish.New(scenarioStore, sysboxClient, publish.ClockFunc(time.Now))
	builder := buildcampaign.New(scenarioStore, campaignStore)
	lifecycleService := lifecycle.New(campaignStateStore, time.Now, cfg.readyTTL)
	resetter := reset.New(store, reset.ClockFunc(time.Now), cfg.readyTTL)
	vmEnabled := os.Getenv("CYBERFIELD_VM_ENABLED") == "true"
	var dataplane access.Dataplane = wireguard.New(cfg.wireguardURL, &http.Client{Timeout: 10 * time.Second}, cfg.wireguardControlToken)
	if vmEnabled {
		dataplane = wireguard.NewScoped(cfg.wireguardURL, &http.Client{Timeout: 10 * time.Second}, cfg.wireguardControlToken)
	}
	scoringService := appscoring.New(postgres.NewScoringStore(pool), cfg.masterKey)
	accessUseCase := access.New(accessStore, accessStore, scenarioStore, sysboxClient, accessStore, dataplane, access.ClockFunc(time.Now))
	loop.WithAccessReleaser(accessUseCase)
	activator := activate.New(accessStore, store, accessUseCase, time.Now, cfg.readyTTL)
	if vmEnabled {
		loop.WithVMStartupStateWait()
	}
	serviceTokenPath := os.Getenv("CYBERFIELD_SERVICE_IDENTITY_PATH")
	observationTokenPath := os.Getenv("CYBERFIELD_OBSERVATION_IDENTITY_PATH")
	if observationTokenPath != "" {
		if err := serviceidentity.Ensure(observationTokenPath); err != nil {
			return fmt.Errorf("observation identity: %w", err)
		}
	}

	if serviceTokenPath != "" {
		if err := serviceidentity.Ensure(serviceTokenPath); err != nil {
			return fmt.Errorf("service identity: %w", err)
		}
	}
	runtimeID, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("runtime identity: %w", err)
	}
	assignmentCoordinator := wireResourceExecution(accessStore, loop, lifecycleService, resetter, activator, accessUseCase, cfg.reconcileWorkers, builder)
	loop.WithRuntimeOperations(store, sysboxClient, sysboxClient).WithApplyOperations(store, sysboxClient).WithApplyTTL(cfg.applyTTL)
	exportService := archivedexport.New(pool, os.Getenv("CYBERFIELD_ARCHIVE_ROOT"), os.Getenv("CYBERFIELD_EXPORT_ROOT"))

	api := httpapi.New(httpapi.Dependencies{
		ScenarioRelease:       scenariorelease.New(campaignStore, assignmentCoordinator),
		EnvironmentControl:    environmentcontrol.New(store, assignmentCoordinator, cfg.readyTTL),
		Generations:           store,
		Matches:               campaignStore,
		AssignmentCoordinator: assignmentCoordinator,
		PackageAccess:         accessUseCase,
		ObservationWriter:     store,
		ObservationHealth:     observationHealth(pool, os.Getenv("CYBERFIELD_OBSERVATION_SOURCE_URL")),
		RuntimeID:             runtimeID,
		Readiness:             pool.Ping,
		InstanceID:            os.Getenv("COMPOSE_PROJECT_NAME"),
		Sessions:              postgres.NewSecurityStore(pool).WithMode(cfg.authMode),
		Credentials:           credentials.New(postgres.NewSecurityStore(pool)),
		InternalTokens:        serviceidentity.Verifier{Files: map[string]string{"samplers": serviceTokenPath, "observations": observationTokenPath}},
		Packages:              postgres.NewPackageStore(pool, cfg.masterKey),
		Campaigns:             campaignStore,
		Assignments:           store,
		Participants:          identities,
		Codes:                 campaignStore,
		Observer:              sysboxClient,
		Inventory: func() resourceusage.Inventory {
			if vmEnabled {
				return sysboxClient
			}
			return nil
		}(),
		Scenarios:       scenarioStore,
		Publisher:       publisher,
		Builder:         builder,
		Archiver:        lifecycleService,
		Opener:          lifecycleService,
		Resetter:        resetter,
		Activator:       activator,
		Access:          accessUseCase,
		Scoring:         scoringService,
		Announcements:   postgres.NewAnnouncementStore(pool),
		Admins:          postgres.NewAdminStore(pool, cfg.oauth.Issuer),
		Users:           identities,
		ArchivedExports: exportService,
		Enrollment:      postgres.NewTeamEnrollmentStore(pool),
		MasterKey:       cfg.masterKey,
	})
	api.WithDashboards(dashboards.NewInternalScoreboard(postgres.NewScoringStore(pool)), dashboards.NewPrometheus(cfg.prometheusURL))
	if cfg.authMode == "oidc" {
		if err := api.WithOAuth(ctx, cfg.oauth, identities); err != nil {
			return fmt.Errorf("configure OAuth: %w", err)
		}
	} else {
		api.WithLocal(cfg.authOrigin, identities, postgres.NewLocalAccountStore(pool))
	}

	api.WithLocalAccounts(postgres.NewLocalAccountStore(pool))

	server := &http.Server{Addr: cfg.listenAddr, Handler: api}

	errCh := make(chan error, 1)
	go runReconciler(ctx, loop, cfg.reconcileInterval)
	go runResetRecovery(ctx, resetter, cfg.reconcileInterval)
	go runCampaignExpiry(ctx, lifecycleService, cfg.reconcileInterval)
	go runAccessExpiry(ctx, accessUseCase, cfg.reconcileInterval)
	go runAccessRecovery(ctx, accessUseCase, cfg.accessRecoveryInterval)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		errCh <- server.Shutdown(shutdownCtx)
	}()

	log.Printf("cyberfieldd listening on %s", cfg.listenAddr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return <-errCh
}

// runReconciler drives the convergence loop on a ticker until ctx is done.
// Each round is fire-and-forget: a failed round is logged and the next tick
// simply re-derives work from whatever state actually committed, per the
// loop's own design.
type expiredCampaignArchiver interface {
	Expire(context.Context) ([]string, error)
}

func runReconciler(ctx context.Context, loop *reconcile.Loop, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			report, err := loop.RunRound(ctx)
			if err != nil {
				log.Printf("reconcile round considered=%d failed=%d timed_out=%d elapsed=%s error=%v", report.Considered, report.Failed, report.TimedOut, report.Elapsed, err)
			}
		}
	}
}

func runAccessExpiry(ctx context.Context, accessService *access.UseCase, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Each sweep gets its own budget: sharing one window let a slow
			// expiry round leave the revocation retry with nothing.
			expiry, cancelExpiry := context.WithTimeout(ctx, 10*time.Second)
			if err := accessService.ReconcileExpired(expiry, time.Now()); err != nil {
				log.Printf("access expiry: %v", err)
			}
			cancelExpiry()
			revocations, cancelRevocations := context.WithTimeout(ctx, 10*time.Second)
			if err := accessService.ReconcileRevocations(revocations); err != nil {
				log.Printf("access revocation retry: %v", err)
			}
			cancelRevocations()
		}
	}
}

// runAccessRecovery re-registers the peers of still-valid leases on every tick,
// so a WireGuard data plane that restarted is repopulated without any team
// having to fetch a new package. The data plane treats a replay of an unchanged
// grant as a no-op, so a healthy round costs one request per live peer.
func runAccessRecovery(ctx context.Context, accessService *access.UseCase, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := accessService.ReconcileActive(bounded); err != nil {
				log.Printf("access recovery: %v", err)
			}
			cancel()
		}
	}
}

func loadConfig() (config, error) {
	if os.Getenv("CYBERFIELD_RESOURCE_EXECUTION") != "" {
		return config{}, fmt.Errorf("remove CYBERFIELD_RESOURCE_EXECUTION: durable execution is the only supported runtime")
	}
	mode, err := parseAuthMode(os.Getenv("CYBERFIELD_AUTH_MODE"))
	if err != nil {
		return config{}, err
	}
	if mode == "oidc" && os.Getenv("OAUTH_CLIENT_ID") == "" {
		return config{}, errors.New("OAUTH_CLIENT_ID required in oidc mode")
	}
	if mode == "local" {
		if os.Getenv("OAUTH_CLIENT_ID") != "" {
			return config{}, errors.New("OAUTH_CLIENT_ID must be empty in local mode")
		}
		if os.Getenv("LOCAL_ADMIN_USERNAME") == "" {
			return config{}, errors.New("LOCAL_ADMIN_USERNAME required in local mode")
		}
		if err := httpapi.ValidLocalOrigin(os.Getenv("CYBERFIELD_AUTH_ORIGIN")); err != nil {
			return config{}, err
		}
	}
	applyTTL, err := time.ParseDuration(getenv("CYBERFIELD_APPLY_TTL", "12s"))
	if err != nil {
		return config{}, fmt.Errorf("CYBERFIELD_APPLY_TTL: %w", err)
	}
	readyTTL, err := time.ParseDuration(getenv("CYBERFIELD_READY_TTL", "30m"))
	if err != nil || readyTTL <= 0 {
		if err != nil {
			return config{}, fmt.Errorf("CYBERFIELD_READY_TTL: %w", err)
		}
		return config{}, errors.New("CYBERFIELD_READY_TTL must be greater than zero")
	}
	reconcileInterval, err := time.ParseDuration(getenv("CYBERFIELD_RECONCILE_INTERVAL", "5s"))
	if err != nil {
		return config{}, fmt.Errorf("CYBERFIELD_RECONCILE_INTERVAL: %w", err)
	}
	// Recovery replays every live peer, so it runs on its own slower tick than
	// the convergence loop: it is a safety net for a restarted data plane, not a
	// hot path. The floor keeps a typo from turning it into a busy loop that
	// competes for the same gate every operation takes.
	accessRecoveryInterval, err := time.ParseDuration(getenv("CYBERFIELD_ACCESS_RECOVERY_INTERVAL", "30s"))
	if err != nil {
		return config{}, fmt.Errorf("CYBERFIELD_ACCESS_RECOVERY_INTERVAL: %w", err)
	}
	if accessRecoveryInterval < time.Second {
		return config{}, fmt.Errorf("CYBERFIELD_ACCESS_RECOVERY_INTERVAL must be at least 1s; got %s", accessRecoveryInterval)
	}
	rebuildBudget, err := strconv.Atoi(getenv("CYBERFIELD_REBUILD_BUDGET", "2"))
	if err != nil {
		return config{}, fmt.Errorf("CYBERFIELD_REBUILD_BUDGET: %w", err)
	}
	reconcileWorkers, err := strconv.Atoi(getenv("CYBERFIELD_RECONCILE_WORKERS", "1"))
	if err != nil || reconcileWorkers < 1 {
		return config{}, fmt.Errorf("CYBERFIELD_RECONCILE_WORKERS must be at least 1")
	}

	if err := validateReconcileWorkers(reconcileWorkers); err != nil {
		return config{}, err
	}

	return config{
		authMode:           mode,
		authOrigin:         os.Getenv("CYBERFIELD_AUTH_ORIGIN"),
		localAdminUsername: os.Getenv("LOCAL_ADMIN_USERNAME"),
		localAdminPassword: os.Getenv("LOCAL_ADMIN_PASSWORD"),
		oauth: uaaa.Config{
			ClientID: os.Getenv("OAUTH_CLIENT_ID"), ClientSecret: os.Getenv("OAUTH_CLIENT_SECRET"),
			Issuer:       getenv("OAUTH_ISSUER", "https://unifiedauth.pku.edu.cn"),
			AuthorizeURL: getenv("OAUTH_AUTHORIZE_URL", "https://unifiedauth.pku.edu.cn/oauth/authorize"),
			TokenURL:     getenv("OAUTH_TOKEN_URL", "https://unifiedauth.pku.edu.cn/oauth/token"),
			UserInfoURL:  getenv("OAUTH_USERINFO_URL", "https://unifiedauth.pku.edu.cn/oauth/userinfo"),
			JWKSURL:      getenv("OAUTH_JWKS_URL", "https://unifiedauth.pku.edu.cn/api/public/jwks"),
			RedirectURL:  getenv("OAUTH_REDIRECT_URL", "http://localhost:39888/auth/oauth/callback"),
			Scope:        getenv("OAUTH_SCOPE", "openid profile email student_id"),
			StudentIDKey: getenv("OAUTH_STUDENT_ID_KEY", "student_id"), NameKey: getenv("OAUTH_NAME_KEY", "name"), EmailKey: getenv("OAUTH_EMAIL_KEY", "email"), SuperAdminStudentID: os.Getenv("OAUTH_SUPER_ADMIN_STUDENT_ID"),
			AllowInsecureHTTP: getenv("OAUTH_ALLOW_INSECURE_HTTP", "false") == "true",
		},
		databaseURL:            getenv("CYBERFIELD_DATABASE_URL", "postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable"),
		sysboxURL:              getenv("CYBERFIELD_SYSBOX_URL", "http://127.0.0.1:8080"),
		sysboxAPIToken:         os.Getenv("SYSBOX_API_TOKEN"),
		wireguardControlToken:  os.Getenv("CYBERFIELD_WG_CONTROL_TOKEN"),
		wireguardURL:           getenv("CYBERFIELD_WG_URL", "http://127.0.0.1:9881"),
		prometheusURL:          getenv("CYBERFIELD_PROMETHEUS_URL", "http://prometheus:9090"),
		masterKey:              []byte(os.Getenv("CYBERFIELD_MASTER_KEY")),
		applyTTL:               applyTTL,
		readyTTL:               readyTTL,
		rebuildBudget:          rebuildBudget,
		listenAddr:             getenv("CYBERFIELD_LISTEN_ADDR", "127.0.0.1:39880"),
		reconcileInterval:      reconcileInterval,
		accessRecoveryInterval: accessRecoveryInterval,
		reconcileWorkers:       reconcileWorkers,
	}, nil
}

func parseAuthMode(value string) (string, error) {
	if value != "oidc" && value != "local" {
		return "", errors.New("CYBERFIELD_AUTH_MODE must be oidc or local")
	}
	return value, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// Expiry runs independently so a slow environment teardown cannot delay closure.
func runCampaignExpiry(ctx context.Context, archiver expiredCampaignArchiver, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
		ids, err := archiver.Expire(bounded)
		cancel()
		if err != nil {
			log.Printf("archive expired campaigns: %v", err)
		} else if len(ids) > 0 {
			log.Printf("auto-archived campaigns: %v", ids)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
