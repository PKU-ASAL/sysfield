// Command sysfield-match is the composition root: it loads configuration from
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
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	scenariorelease "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scenariorelease"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/archivedexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/httpapi"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/privateinputs"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/subnetinventory"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/uaaa"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/wireguard"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/environmentcontrol"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/lifecycle"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/placement"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/publish"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	appscoring "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"github.com/jackc/pgx/v5/pgxpool"
)

// config is everything the process needs, read from the environment with
// plain os.Getenv — no config framework. Defaults keep a local run working
// against the compose stack in this repository.
type config struct {
	oauth                    uaaa.Config
	authMode                 string
	localRegistrationEnabled bool
	authOrigin               string
	localAdminUsername       string
	localAdminPassword       string
	databaseURL              string
	sysboxURL                string
	sysboxAPIToken           string
	wireguardURL             string
	wireguardControlToken    string
	prometheusURL            string
	masterKey                []byte // HMAC key shared by canary derivation, apply inputs, and verify-flag; empty is allowed for dev but means every derived canary shares one key
	applyTTL                 time.Duration
	readyTTL                 time.Duration
	rebuildBudget            int
	listenAddr               string
	reconcileInterval        time.Duration
	accessRecoveryInterval   time.Duration
	reconcileWorkers         int
}

func main() {
	configenv.MustUseCurrent()
	if len(os.Args) > 1 {
		var err error
		switch {
		case len(os.Args) == 2 && os.Args[1] == "local-admin-reset":
			err = runLocalAdminReset()
		case os.Args[1] == "issue-service-credential":
			err = runIssueServiceCredential(os.Args[2:])
		case os.Args[1] == "worker-registry":
			err = runWorkerRegistry(os.Args[2:])
		case os.Args[1] == "service-credential-status":
			err = runServiceCredentialStatus(os.Args[2:])
		default:
			fmt.Fprintln(os.Stderr, "usage: sysfield-match [local-admin-reset | issue-service-credential ... | service-credential-status ... | worker-registry ...]")
			os.Exit(2)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "sysfield-match:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sysfield-match:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if err := wireguard.ValidateControlToken(cfg.wireguardControlToken); err != nil && os.Getenv("SYSFIELD_GATEWAYS_JSON") == "" && !workerregistry.DatabaseMode(os.Getenv) {
		return err
	}
	if len(cfg.masterKey) < 32 {
		return fmt.Errorf("SYSFIELD_MASTER_KEY must be at least 32 bytes (generate with `openssl rand -hex 32`); got %d", len(cfg.masterKey))
	}

	privateInputs, err := privateinputs.New(os.Getenv("SYSFIELD_RUNTIME_INPUTS_JSON"))
	if err != nil {
		return fmt.Errorf("SYSFIELD_RUNTIME_INPUTS_JSON: %w", err)
	}

	invitationTTL, err := configenv.InvitationTTL(os.Getenv("SYSFIELD_INVITATION_TTL"))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Which workers exist comes from the database when it holds any, otherwise from the environment variables
	// (see resolveRegistry). The database is only peeked at here, read-only and without migrating: a runtime
	// that is not compatible must still be refused before this process changes anything in the database.
	pool, poolErr := pgxpool.New(ctx, cfg.databaseURL)
	if poolErr == nil {
		defer pool.Close()
	}
	var workerStore *postgres.WorkerStore
	registry := registrySettings{sysbox: os.Getenv("SYSFIELD_SYSBOX_WORKERS_JSON"), gateways: os.Getenv("SYSFIELD_GATEWAYS_JSON"), subnets: os.Getenv("SYSFIELD_SUBNET_INVENTORY_URLS")}
	if poolErr == nil {
		if workerStore, err = postgres.NewWorkerStore(pool, cfg.masterKey); err != nil {
			return err
		}
		if registry, err = peekRegistry(ctx, workerStore, os.Getenv); err != nil {
			return err
		}
	}
	var gateways *wireguard.Registry
	if registry.empty {
		gateways = wireguard.EmptyRegistry(&http.Client{Timeout: 10 * time.Second})
	} else if registry.gateways != "" {
		gateways, err = wireguard.NewRegistry(registry.gateways, &http.Client{Timeout: 10 * time.Second})
		if err != nil {
			return err
		}
		if os.Getenv("SYSFIELD_VM_ENABLED") == "true" {
			gateways.WithRequiredScope()
		}
	} else if err := wireguard.ValidateControlToken(cfg.wireguardControlToken); err != nil {
		return err
	}
	subnets := subnetinventory.NewEmpty()
	if !registry.empty {
		if subnets, err = subnetinventory.New(registry.subnets); err != nil {
			return fmt.Errorf("SYSFIELD_SUBNET_INVENTORY_URLS: %w", err)
		}
	}

	// Every execution host runs its own Sysbox. The fleet sends each topology's
	// operations to the worker this control plane recorded for it.
	sysboxClient := sysbox.NewEmptyFleet()
	if !registry.empty {
		workers, err := runtimeWorkers(registry.sysbox, cfg.sysboxURL, cfg.sysboxAPIToken)
		if err != nil {
			return err
		}
		if sysboxClient, err = sysbox.NewFleet(workers); err != nil {
			return err
		}
	}

	if err := verifyRuntimeAdmission(ctx, sysboxClient); err != nil {
		return err
	}

	if poolErr != nil {
		return fmt.Errorf("open postgres pool: %w", poolErr)
	}
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}
	placements := postgres.NewRuntimePlacementStore(pool)
	sysboxClient.WithPlacements(placements)
	if registry.table {
		go newRegistryLoader(workerStore, sysboxClient, gateways, subnets, registry.epoch, sysboxClient.Names()).Run(ctx, 5*time.Second)
	}

	store := postgres.NewAssignmentRepository(pool, cfg.rebuildBudget).WithFlagKey(cfg.masterKey).WithSubnetExclusions(subnets.ExcludedIndexes).WithSubnetInventory(subnets)

	identities := postgres.NewIdentityRepository(pool)
	scenarioStore := postgres.NewScenarioStore(pool)
	campaignStore := postgres.NewCampaignRepository(pool).WithInvitationTTL(invitationTTL)
	campaignStateStore := campaignStore
	accessStore := postgres.NewAccessStore(pool)
	if cfg.localAdminUsername != "" {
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
	loop.WithRuntimeInputs(privateInputs)
	publisher := publish.New(scenarioStore, sysboxClient, publish.ClockFunc(time.Now))
	builder := buildcampaign.New(scenarioStore, campaignStore)
	lifecycleService := lifecycle.New(campaignStateStore, time.Now, cfg.readyTTL)
	resetter := reset.New(store, reset.ClockFunc(time.Now), cfg.readyTTL).WithWorkers(func(context.Context) []string { return sysboxClient.Names() }).WithResidue(store, func(ctx context.Context, worker string) (string, bool) {
		for _, w := range sysboxClient.Workers(ctx) {
			if w.Name != worker {
				continue
			}
			switch {
			case w.Cordoned:
				return "worker is cordoned or retired", false
			case !w.Available:
				return "runtime capability probe failed at " + time.Now().UTC().Format(time.RFC3339), false
			}
			return "worker answers as a runtime and accepts work", true
		}
		return "worker is not in the registry", false
	})
	vmEnabled := os.Getenv("SYSFIELD_VM_ENABLED") == "true"
	var dataplane access.Dataplane = wireguard.New(cfg.wireguardURL, &http.Client{Timeout: 10 * time.Second}, cfg.wireguardControlToken)
	if vmEnabled {
		dataplane = wireguard.NewScoped(cfg.wireguardURL, &http.Client{Timeout: 10 * time.Second}, cfg.wireguardControlToken)
	}
	scoringService := appscoring.New(postgres.NewScoringStore(pool), cfg.masterKey)
	accessUseCase := access.New(accessStore, accessStore, scenarioStore, sysboxClient, accessStore, dataplane, access.ClockFunc(time.Now))
	if gateways != nil {
		accessUseCase.WithPlacementRouting(sysboxClient, accessStore, gateways)
	}
	loop.WithAccessReleaser(accessUseCase)
	activator := activate.New(accessStore, store, accessUseCase, time.Now, cfg.readyTTL)
	serviceTokenPath := os.Getenv("SYSFIELD_SERVICE_IDENTITY_PATH")
	observationTokenPath := os.Getenv("SYSFIELD_OBSERVATION_IDENTITY_PATH")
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
	loop.WithPlacement(placement.New(sysboxClient, placements).WithAdmission(sysboxClient))
	exportService := archivedexport.New(pool, os.Getenv("SYSFIELD_ARCHIVE_ROOT"), os.Getenv("SYSFIELD_EXPORT_ROOT"))

	bscore := postgres.NewBScoreStore(pool)
	api := httpapi.New(httpapi.Dependencies{BScore: bscore,
		Submissions:           postgres.NewScoringStore(pool),
		TeamProgress:          postgres.NewScoringStore(pool),
		TeamNames:             &enrollment.Names{Store: postgres.NewTeamEnrollmentStore(pool).WithInvitationTTL(invitationTTL)},
		ScenarioRelease:       scenariorelease.New(campaignStore, assignmentCoordinator),
		EnvironmentControl:    environmentcontrol.New(store, assignmentCoordinator, cfg.readyTTL),
		Generations:           store,
		SLATargets:            sysboxClient,
		Runtime:               &httpapi.RuntimeJournal{Placements: placements, Operations: store, Residues: store},
		Matches:               campaignStore,
		AssignmentCoordinator: assignmentCoordinator,
		PackageAccess:         accessUseCase,
		ObservationWriter:     store,
		ObservationHealth:     observationHealth(pool, os.Getenv("SYSFIELD_OBSERVATION_SOURCE_URL")),
		RuntimeID:             runtimeID,
		Readiness:             pool.Ping,
		InstanceID:            os.Getenv("COMPOSE_PROJECT_NAME"),
		Sessions:              postgres.NewSecurityStore(pool),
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
		Enrollment:      postgres.NewTeamEnrollmentStore(pool).WithInvitationTTL(invitationTTL),
		Invitations: &enrollment.Invitations{Store: postgres.NewTeamEnrollmentStore(pool).WithInvitationTTL(invitationTTL), CreateTeam: func(ctx context.Context, input enrollment.TeamInput) (enrollment.TeamResult, error) {
			result, err := builder.AddTeam(ctx, cfg.masterKey, buildcampaign.AddTeamInput{CampaignID: input.CampaignID, Name: input.Name, ContactEmail: input.Email, InvitationHash: input.InvitationHash, RequestKey: input.RequestKey, RequestDigest: input.RequestDigest})
			return enrollment.TeamResult{TeamID: result.TeamID, Created: result.Created}, err
		}},
		MasterKey: cfg.masterKey,
	})
	api.WithDashboards(dashboards.NewInternalScoreboard(postgres.NewScoringStore(pool)), dashboards.NewPrometheus(cfg.prometheusURL))
	api.WithLocal(cfg.authOrigin, identities, postgres.NewLocalAccountStore(pool))
	if cfg.authMode == "oidc" {
		if err := api.WithOAuth(ctx, cfg.oauth, identities); err != nil {
			return fmt.Errorf("configure OAuth: %w", err)
		}
	}

	api.WithLocalAccounts(postgres.NewLocalAccountStore(pool))
	api.WithLocalRegistration(cfg.localRegistrationEnabled)

	server := &http.Server{Addr: cfg.listenAddr, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, Handler: api}

	errCh := make(chan error, 1)
	go runBScore(ctx, bscore)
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

	log.Printf("sysfield-match listening on %s", cfg.listenAddr)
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
	if os.Getenv("SYSFIELD_RESOURCE_EXECUTION") != "" {
		return config{}, fmt.Errorf("remove SYSFIELD_RESOURCE_EXECUTION: durable execution is the only supported runtime")
	}
	mode, err := parseAuthMode(os.Getenv("SYSFIELD_AUTH_MODE"))
	if err != nil {
		return config{}, err
	}
	registrationValue := getenv("SYSFIELD_LOCAL_REGISTRATION_ENABLED", "false")
	if registrationValue != "true" && registrationValue != "false" {
		return config{}, errors.New("SYSFIELD_LOCAL_REGISTRATION_ENABLED must be true or false")
	}
	if err := configenv.ValidateOrigin(os.Getenv("SYSFIELD_AUTH_ORIGIN")); err != nil {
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
	}
	applyTTL, err := time.ParseDuration(getenv("SYSFIELD_APPLY_TTL", "12s"))
	if err != nil {
		return config{}, fmt.Errorf("SYSFIELD_APPLY_TTL: %w", err)
	}
	readyTTL, err := time.ParseDuration(getenv("SYSFIELD_READY_TTL", "30m"))
	if err != nil || readyTTL <= 0 {
		if err != nil {
			return config{}, fmt.Errorf("SYSFIELD_READY_TTL: %w", err)
		}
		return config{}, errors.New("SYSFIELD_READY_TTL must be greater than zero")
	}
	reconcileInterval, err := time.ParseDuration(getenv("SYSFIELD_RECONCILE_INTERVAL", "5s"))
	if err != nil {
		return config{}, fmt.Errorf("SYSFIELD_RECONCILE_INTERVAL: %w", err)
	}
	// Recovery replays every live peer, so it runs on its own slower tick than
	// the convergence loop: it is a safety net for a restarted data plane, not a
	// hot path. The floor keeps a typo from turning it into a busy loop that
	// competes for the same gate every operation takes.
	accessRecoveryInterval, err := time.ParseDuration(getenv("SYSFIELD_ACCESS_RECOVERY_INTERVAL", "30s"))
	if err != nil {
		return config{}, fmt.Errorf("SYSFIELD_ACCESS_RECOVERY_INTERVAL: %w", err)
	}
	if accessRecoveryInterval < time.Second {
		return config{}, fmt.Errorf("SYSFIELD_ACCESS_RECOVERY_INTERVAL must be at least 1s; got %s", accessRecoveryInterval)
	}
	rebuildBudget, err := strconv.Atoi(getenv("SYSFIELD_REBUILD_BUDGET", "2"))
	if err != nil {
		return config{}, fmt.Errorf("SYSFIELD_REBUILD_BUDGET: %w", err)
	}
	reconcileWorkers, err := strconv.Atoi(getenv("SYSFIELD_RECONCILE_WORKERS", "1"))
	if err != nil || reconcileWorkers < 1 {
		return config{}, fmt.Errorf("SYSFIELD_RECONCILE_WORKERS must be at least 1")
	}

	if err := validateReconcileWorkers(reconcileWorkers); err != nil {
		return config{}, err
	}

	return config{
		authMode:                 mode,
		localRegistrationEnabled: registrationValue == "true",
		authOrigin:               os.Getenv("SYSFIELD_AUTH_ORIGIN"),
		localAdminUsername:       os.Getenv("LOCAL_ADMIN_USERNAME"),
		localAdminPassword:       os.Getenv("LOCAL_ADMIN_PASSWORD"),
		oauth: uaaa.Config{
			ClientID: os.Getenv("OAUTH_CLIENT_ID"), ClientSecret: os.Getenv("OAUTH_CLIENT_SECRET"),
			Issuer:       getenv("OAUTH_ISSUER", "https://unifiedauth.pku.edu.cn"),
			AuthorizeURL: getenv("OAUTH_AUTHORIZE_URL", "https://unifiedauth.pku.edu.cn/oauth/authorize"),
			TokenURL:     getenv("OAUTH_TOKEN_URL", "https://unifiedauth.pku.edu.cn/oauth/token"),
			UserInfoURL:  getenv("OAUTH_USERINFO_URL", "https://unifiedauth.pku.edu.cn/oauth/userinfo"),
			JWKSURL:      getenv("OAUTH_JWKS_URL", "https://unifiedauth.pku.edu.cn/api/public/jwks"),
			RedirectURL:  os.Getenv("SYSFIELD_AUTH_ORIGIN") + "/auth/oauth/callback",
			Scope:        getenv("OAUTH_SCOPE", "openid profile email student_id"),
			StudentIDKey: getenv("OAUTH_STUDENT_ID_KEY", "student_id"), NameKey: getenv("OAUTH_NAME_KEY", "name"), EmailKey: getenv("OAUTH_EMAIL_KEY", "email"), SuperAdminStudentID: os.Getenv("OAUTH_SUPER_ADMIN_STUDENT_ID"),
			AllowInsecureHTTP: getenv("OAUTH_ALLOW_INSECURE_HTTP", "false") == "true",
		},
		databaseURL:            getenv("SYSFIELD_DATABASE_URL", "postgres://sysfield:sysfield@localhost:5432/sysfield?sslmode=disable"),
		sysboxURL:              getenv("SYSFIELD_SYSBOX_URL", "http://127.0.0.1:8080"),
		sysboxAPIToken:         os.Getenv("SYSBOX_API_TOKEN"),
		wireguardControlToken:  os.Getenv("SYSFIELD_WG_CONTROL_TOKEN"),
		wireguardURL:           getenv("SYSFIELD_WG_URL", "http://127.0.0.1:9881"),
		prometheusURL:          getenv("SYSFIELD_PROMETHEUS_URL", "http://prometheus:9090"),
		masterKey:              []byte(os.Getenv("SYSFIELD_MASTER_KEY")),
		applyTTL:               applyTTL,
		readyTTL:               readyTTL,
		rebuildBudget:          rebuildBudget,
		listenAddr:             getenv("SYSFIELD_LISTEN_ADDR", "127.0.0.1:39880"),
		reconcileInterval:      reconcileInterval,
		accessRecoveryInterval: accessRecoveryInterval,
		reconcileWorkers:       reconcileWorkers,
	}, nil
}

func parseAuthMode(value string) (string, error) {
	if value != "oidc" && value != "local" {
		return "", errors.New("SYSFIELD_AUTH_MODE must be oidc or local")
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
