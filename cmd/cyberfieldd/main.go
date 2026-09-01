package main

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/competitionrunner"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/scenarioverify"
	"github.com/pku-asal/cyberfield/internal/infra/ansible"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	ingressclient "github.com/pku-asal/cyberfield/internal/infra/ingress/client"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	riveradapter "github.com/pku-asal/cyberfield/internal/infra/river"
	"github.com/pku-asal/cyberfield/internal/infra/secret"
	"github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/pku-asal/cyberfield/internal/infra/tetragon"
	"github.com/pku-asal/cyberfield/internal/platform/config"
	cfapi "github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		slog.Error("cyberfieldd stopped", "error", err)
		os.Exit(1)
	}
}

const (
	// workerSoftStopTimeout bounds a graceful worker shutdown: in-flight job
	// contexts are cancelled once it elapses, escalating to a hard stop. It must
	// leave room for the slowest job to finish; guest execution and Ansible runs
	// are the long ones.
	workerSoftStopTimeout = 30 * time.Second
	// workerShutdownTimeout must exceed workerSoftStopTimeout so Stop observes
	// the soft deadline rather than being cut off before it.
	workerShutdownTimeout = 45 * time.Second
)

func run(parent context.Context, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: cyberfieldd [api|worker|all]")
	}
	mode := ""
	if len(args) == 1 {
		mode = args[0]
	}
	cfg, err := config.Load(mode)
	if err != nil {
		return err
	}
	if cfg.Mode != "api" && cfg.Mode != "worker" && cfg.Mode != "all" {
		return fmt.Errorf("mode must be api, worker, or all")
	}
	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ingressClient := ingressclient.UnixClient{Path: cfg.IngressHelperSocket}
	if runsWorkers(cfg.Mode) {
		readinessCtx, cancel := context.WithTimeout(ctx, cfg.HTTPTimeout)
		err = ensureIngressAgentReady(readinessCtx, ingressClient, cfg.IngressInterface, cfg.IngressGatewayPublicKey)
		cancel()
		if err != nil {
			return err
		}
	}
	store, err := postgres.Open(ctx, cfg.DatabaseURL, postgres.WithNetworkConfig(postgres.NetworkConfig{
		AddressSpace:  cfg.NetworkAddressSpace,
		SubnetBits:    cfg.NetworkSubnetBits,
		Cooldown:      cfg.NetworkLeaseCooldown,
		ReservedCIDRs: cfg.NetworkReservedCIDRs,
	}))
	if err != nil {
		return err
	}
	defer store.Close()
	var profileStore access.AccessProfileStore
	var profileCleanup *access.ProfileService
	var secretStore *secret.LocalStore
	if len(cfg.SecretMasterKey) == 32 {
		secretStore, err = secret.NewLocalStore(cfg.SecretDirectory, cfg.SecretMasterKey)
		if err != nil {
			return fmt.Errorf("initialize secret store: %w", err)
		}
		profileCleanup = &access.ProfileService{Records: store, Secrets: secretStore}
		profileStore = profileCleanup
	}
	artifacts := artifact.NewLocalStore(cfg.ArtifactDirectory)
	sandboxService := sandbox.NewService(store, store)
	app := scenario.NewServiceWithArtifacts(store, sandboxService, artifacts,
		scenario.WithNetworkPreflight(cfg.NetworkAddressSpace, cfg.NetworkReservedCIDRs),
		scenario.WithInitializationValidator(initialization.BundleValidator{}),
		scenario.WithScenarioVerificationValidator(scenarioverify.BundleValidator{}),
		scenario.WithObservationManifestValidator(observation.BundleValidator{}),
	)
	var helper access.Helper = ingressClient
	ingressService := &access.Service{Sandboxes: store, Networks: store, Leases: store, Requests: store, Intents: store, Helper: helper, GatewayPublicKey: cfg.IngressGatewayPublicKey, Endpoint: cfg.IngressEndpoint, RunnerClientPool: cfg.IngressRunnerClientPool}
	connectionService := &access.ConnectionService{Store: store, Profiles: profileStore, Ingress: ingressService}
	observationRegistrar := &observation.Registrar{Sandboxes: store, Manifests: app, Competitions: store, Store: store, ExternalRefs: map[observation.SourceType]string{observation.SourceTetragon: cfg.TetragonExternalRefTemplate}}
	competitionService := &competition.Service{Store: store, Revisions: app, AccessRevoker: ingressService, Registrar: observationRegistrar}
	var values *initialization.GeneratedValueService
	if secretStore != nil {
		values = initialization.NewGeneratedValueService(store, secretStore)
		competitionService.Values = values
	}
	errCh := make(chan error, 3)
	var client *river.Client[pgx.Tx]
	if runsWorkers(cfg.Mode) {
		provider, err := sysbox.NewAuthenticatedProvider(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxAgentID, cfg.SysboxToken)
		if err != nil {
			return err
		}
		infrastructureEvaluator, err := sysbox.NewEvaluationClient(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxToken, cfg.SysboxAgentID)
		if err != nil {
			return err
		}
		provisioner := sandbox.NewProvisioner(store, store, store, provider)
		if secretStore == nil {
			return fmt.Errorf("initialize secret store: unavailable")
		}
		ansibleExecutor, err := ansible.NewHostExecutor(ansible.Config{
			Binary:         cfg.AnsiblePlaybook,
			PluginPath:     cfg.AnsiblePluginDirectory,
			WorkRoot:       cfg.AnsibleTempDirectory,
			SysboxToken:    cfg.SysboxToken,
			MaxOutputBytes: int(cfg.AnsibleMaxOutputBytes),
			MaxTimeout:     cfg.AnsibleTimeout,
		})
		if err != nil {
			return fmt.Errorf("initialize Ansible executor: %w", err)
		}
		guestExecutor, err := sysbox.NewGuestExecutor(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxToken, 250*time.Millisecond, 240)
		if err != nil {
			return fmt.Errorf("initialize guest executor: %w", err)
		}
		nodeAddresses, err := sysbox.NewNodeAddressResolver(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxToken)
		if err != nil {
			return fmt.Errorf("initialize node address resolver: %w", err)
		}
		scenarioVerifier, err := competitionrunner.NewRuntimeVerifier(store, store, artifacts, guestExecutor, nodeAddresses)
		if err != nil {
			return fmt.Errorf("initialize competition scenario verifier: %w", err)
		}
		if values == nil {
			return errors.New("generated value secret store is required in worker mode")
		}
		initializer := initialization.NewInitializer(store, store, artifacts, values, ansibleExecutor, cfg.SysboxURL, 3)
		verifier := initialization.NewInitializationVerifier(store, store, artifacts, initialization.NewValueVerifier(guestExecutor), cfg.SysboxURL, 3)
		destroyer := sandbox.NewDestroyer(store, store, provider).WithAccessRevoker(ingressService)
		abortCoordinator := &competition.PreparationAbortCoordinator{Store: store, Destroyer: store, Values: values}
		abortCoordinator.Ingress = ingressCleanupObserver{helper: ingressClient}
		driver := riverpgxv5.New(store.Pool())
		migrator, err := rivermigrate.New(driver, nil)
		if err != nil {
			return err
		}
		if _, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
			return fmt.Errorf("migrate river: %w", err)
		}
		workers := river.NewWorkers()
		preparationRunner := &competitionrunner.Runner{Store: store, Verifier: scenarioVerifier}
		preparationWorkflow := &competition.PreparationWorkflow{Store: store, Runner: preparationRunner, OnItemReady: func(ctx context.Context, preparationID string) error {
			p, err := store.GetPreparation(ctx, preparationID)
			if err != nil {
				return err
			}
			c, err := store.GetCompetition(ctx, p.CompetitionID)
			if err != nil {
				return err
			}
			if c.State != competition.CompetitionPreparing {
				return nil
			}
			_, err = competitionService.MarkPreparationReady(ctx, c.ID, p.ID, c.Version)
			if errors.Is(err, competition.ErrInvalidPreparation) || errors.Is(err, sandbox.ErrConflict) {
				return nil
			}
			return err
		}}
		river.AddWorker(workers, riveradapter.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
		river.AddWorker(workers, riveradapter.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
		river.AddWorker(workers, riveradapter.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
		river.AddWorker(workers, (&riveradapter.AccessApplyWorker{Handle: func(ctx context.Context, job access.AccessJob) error {
			return ingressService.ApplyLease(ctx, job.LeaseID)
		}}).WithFinalizer(func(ctx context.Context, job access.AccessJob, _ error) error {
			return finalizeAccessApplyFailure(ctx, ingressService, job)
		}))
		river.AddWorker(workers, (&riveradapter.AccessRevokeWorker{Handle: func(ctx context.Context, job access.AccessJob) error {
			_, err := ingressService.Revoke(ctx, job.LeaseID)
			return err
		}}).WithFinalizer(func(ctx context.Context, job access.AccessJob, _ error) error {
			return finalizeAccessRevokeFailure(ctx, store, job)
		}))
		river.AddWorker(workers, riveradapter.NewDestroyWorker(destroyer.Handle).WithFinalizer(destroyer.FinalizeFailure))
		river.AddWorker(workers, riveradapter.NewPreparationWorkflowWorker(preparationWorkflow))
		river.AddWorker(workers, riveradapter.NewPreparationReplacementWorker(preparationWorkflow))
		river.AddWorker(workers, riveradapter.NewPreparationAbortWorker(abortCoordinator))
		client, err = river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{
			river.QueueDefault:       {MaxWorkers: cfg.WorkerConcurrency},
			"competition-parallel":   {MaxWorkers: cfg.CompetitionParallelism},
			"competition-serialized": {MaxWorkers: 1},
		}, Workers: workers, SoftStopTimeout: workerSoftStopTimeout})
		if err != nil {
			return err
		}
		dispatcher := riveradapter.NewDispatcher(store, riveradapter.NewRiverInserter(client), time.Minute)
		// River treats cancellation of the context passed to Start as a *hard*
		// stop: every in-flight job context is cancelled immediately. Handing it
		// the signal context therefore made each SIGTERM abort running jobs and
		// record a bogus `context canceled` failure, and made the Stop below
		// dead code. Start gets its own lifetime instead; the signal path calls
		// Stop, which lets in-flight jobs finish (bounded by SoftStopTimeout).
		workerCtx, stopWorkers := context.WithCancel(context.WithoutCancel(ctx))
		defer stopWorkers()
		if err := client.Start(workerCtx); err != nil {
			return err
		}
		go dispatchLoop(ctx, dispatcher, errCh)
		go ingressReconcileLoop(ctx, ingressService)
		go connectionReconcileLoop(ctx, connectionService)
		go profileCleanupLoop(ctx, profileCleanup)
		go infrastructureEvidenceLoop(ctx, store, infrastructureEvaluator)
	}
	var server *http.Server
	if cfg.Mode == "api" || cfg.Mode == "all" {
		preflightEvidence := &postgres.PreflightEvidenceProvider{Store: store, Revisions: app, RunnerClientPool: cfg.IngressRunnerClientPool}
		preflightService := &competition.PreflightService{Store: store, Evidence: preflightEvidence}
		tetragonClient := tetragon.Client{Enabled: cfg.TetragonEnabled, HealthURL: cfg.TetragonHealthURL, HTTP: &http.Client{Timeout: cfg.HTTPTimeout}}
		observationRegistrar.Health = tetragonClient
		server = &http.Server{Addr: cfg.ListenAddress, Handler: cfapi.NewServer(cfapi.Dependencies{Application: app, Sandboxes: store, Destroyer: store, Ingress: ingressService, ProfileStore: profileStore, Competition: store, CompetitionState: store, CompetitionLifecycle: competitionService, CompetitionIdempotency: store, CompetitionAbort: competitionService, CompetitionPreflight: preflightService, CanarySubmissions: store, Connections: connectionService, ConnectionQueries: store, Topology: app, Observations: store, ObservationRegistrar: observationRegistrar, AdminToken: cfg.AdminToken, Health: store, Metrics: store}), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if serveErr := server.ListenAndServe(); !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- serveErr
			}
		}()
	}
	var runErr error
	select {
	case <-ctx.Done():
		runErr = nil
	case err := <-errCh:
		runErr = err
	}
	shutdown, cancel := context.WithTimeout(context.Background(), workerShutdownTimeout)
	defer cancel()
	if server != nil {
		if err := server.Shutdown(shutdown); err != nil && runErr == nil {
			runErr = err
		}
	}
	if runsWorkers(cfg.Mode) {
		// Graceful: in-flight jobs run to completion, or to SoftStopTimeout.
		if err := client.Stop(shutdown); err != nil && runErr == nil {
			runErr = err
		}
	}
	return runErr
}

type infrastructureEvidenceStore interface {
	ListInfrastructureEvidenceCandidates(context.Context) ([]scenario.ScenarioRevision, error)
	SaveInfrastructureEvidence(context.Context, postgres.InfrastructureEvidence) error
}

type infrastructureEvaluator interface {
	Evaluate(context.Context, string) (sysbox.EvaluationResult, error)
}

type jobDispatcher interface {
	Dispatch(context.Context, int) (int, error)
}

func collectInfrastructureEvidence(ctx context.Context, store infrastructureEvidenceStore, evaluator infrastructureEvaluator, now time.Time) error {
	if store == nil || evaluator == nil || now.IsZero() {
		return fmt.Errorf("invalid infrastructure evidence collector")
	}
	revisions, err := store.ListInfrastructureEvidenceCandidates(ctx)
	if err != nil {
		return err
	}
	var collectedErr error
	for _, revision := range revisions {
		rendered, renderErr := scenario.RenderInstanceRevision(revision, netip.MustParsePrefix("10.254.254.0/24"))
		if renderErr != nil {
			collectedErr = errors.Join(collectedErr, fmt.Errorf("evaluate revision %s: render failed", revision.ID))
			continue
		}
		result, evaluateErr := evaluator.Evaluate(ctx, string(rendered.Content()))
		if evaluateErr != nil {
			collectedErr = errors.Join(collectedErr, fmt.Errorf("evaluate revision %s: %w", revision.ID, evaluateErr))
			continue
		}
		if result.Decision != "ready" || result.AgentID == "" {
			continue
		}
		observedAt := now.UTC()
		if result.GuestExecAt.After(observedAt) {
			observedAt = result.GuestExecAt.UTC()
		}
		if result.GuestFileAt.After(observedAt) {
			observedAt = result.GuestFileAt.UTC()
		}
		evidence := postgres.InfrastructureEvidence{
			RevisionID: revision.ID, RevisionDigest: revision.Digest, ConfigDigest: result.ConfigDigest, AgentID: result.AgentID,
			Decision: result.Decision, PlanValid: result.PlanValid, PlanApplicable: result.PlanApplicable, EnvelopeComplete: result.EnvelopeComplete,
			Capabilities: result.Capabilities, RequiredCPU: result.RequiredCPU, PhysicalCPU: result.PhysicalCPU, CPUOvercommitRatio: result.CPUOvercommitRatio, AvailableCPU: result.AvailableCPU,
			RequiredMemory: result.RequiredMemory, AvailableMemory: result.AvailableMemory, RequiredDisk: result.RequiredDisk,
			AvailableDisk: result.AvailableDisk, RequiredArtifact: result.RequiredArtifact, AvailableArtifact: result.AvailableArtifact,
			GuestExecAt: result.GuestExecAt, GuestFileAt: result.GuestFileAt, ObservedAt: observedAt, ExpiresAt: observedAt.Add(2 * time.Minute),
		}
		if saveErr := store.SaveInfrastructureEvidence(ctx, evidence); saveErr != nil {
			collectedErr = errors.Join(collectedErr, fmt.Errorf("persist revision %s evidence: %w", revision.ID, saveErr))
		}
	}
	return collectedErr
}

func infrastructureEvidenceLoop(ctx context.Context, store infrastructureEvidenceStore, evaluator infrastructureEvaluator) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := collectInfrastructureEvidence(ctx, store, evaluator, time.Now().UTC()); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("collect infrastructure evidence failed; retrying next interval", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type ingressReconciler interface {
	ReconcileActive(context.Context, int) (int, error)
	ReconcileExpired(context.Context, int) (int, error)
}

type ingressCleanupObserver struct{ helper access.Helper }

func (o ingressCleanupObserver) ObserveCleanupLease(ctx context.Context, leaseID string) (bool, bool, error) {
	operation, err := o.helper.Observe(ctx, leaseID)
	if err != nil {
		return false, false, err
	}
	return operation.PeerPresent, operation.RulesPresent, nil
}

func ingressReconcileLoop(ctx context.Context, service ingressReconciler) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if _, err := service.ReconcileActive(ctx, 1000); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("reconcile active ingress leases failed; retrying next interval", "error", err)
		}
		if _, err := service.ReconcileExpired(ctx, 100); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("reconcile expired ingress leases failed; retrying next interval", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func connectionReconcileLoop(ctx context.Context, service *access.ConnectionService) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := service.Reconcile(ctx); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("reconcile connections failed; retrying", "error", err)
			}
		}
	}
}

type profileCleanupReconciler interface {
	ReconcileAccessProfileCleanups(context.Context, int) (int, error)
}

func profileCleanupLoop(ctx context.Context, service profileCleanupReconciler) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if _, err := service.ReconcileAccessProfileCleanups(ctx, 100); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("reconcile access profile cleanup failed; retrying next interval", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runsWorkers(mode string) bool { return mode == "worker" || mode == "all" }

type ingressReadiness interface {
	Readiness(context.Context) (ingressclient.Health, error)
}

func ensureIngressAgentReady(ctx context.Context, client ingressReadiness, expectedInterface, expectedPublicKey string) error {
	health, err := client.Readiness(ctx)
	if err != nil {
		return fmt.Errorf("ingress agent readiness: %w", err)
	}
	if !health.Ready {
		return fmt.Errorf("ingress agent is not ready")
	}
	if health.Interface != expectedInterface {
		return fmt.Errorf("ingress agent interface does not match configured interface")
	}
	expected, expectedErr := base64.StdEncoding.Strict().DecodeString(expectedPublicKey)
	actual, actualErr := base64.StdEncoding.Strict().DecodeString(health.PublicKey)
	if expectedErr != nil || actualErr != nil || len(expected) != 32 || len(actual) != 32 || subtle.ConstantTimeCompare(expected, actual) != 1 {
		return fmt.Errorf("ingress agent public key does not match configured gateway public key")
	}
	return nil
}

func finalizeAccessApplyFailure(ctx context.Context, service *access.Service, job access.AccessJob) error {
	_, err := service.RevokeAsync(ctx, job.LeaseID)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}

func finalizeAccessRevokeFailure(ctx context.Context, leases access.AccessLeaseRepository, job access.AccessJob) error {
	lease, err := leases.GetAccessLease(ctx, job.LeaseID)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("access lease %s cleanup is still pending", lease.ID())
}

func dispatchLoop(ctx context.Context, dispatcher jobDispatcher, errCh chan<- error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := dispatcher.Dispatch(ctx, 100); err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			slog.Warn("dispatch jobs failed; retrying", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
