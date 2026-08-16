package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/adapter/ansible"
	"github.com/pku-asal/cyberfield/internal/adapter/sysbox"
	cfapi "github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	"github.com/pku-asal/cyberfield/internal/infra/config"
	"github.com/pku-asal/cyberfield/internal/infra/jobs"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	"github.com/pku-asal/cyberfield/internal/infra/secret"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"github.com/pku-asal/cyberfield/internal/workflow"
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
	store, err := postgres.Open(ctx, cfg.DatabaseURL, postgres.WithNetworkConfig(postgres.NetworkConfig{
		AddressSpace: cfg.NetworkAddressSpace,
		SubnetBits:   cfg.NetworkSubnetBits,
		Cooldown:     cfg.NetworkLeaseCooldown,
	}))
	if err != nil {
		return err
	}
	defer store.Close()
	artifacts := artifact.NewLocalStore(cfg.ArtifactDirectory)
	app := workflow.NewServiceWithArtifacts(store, store, artifacts, workflow.WithNetworkPreflight(cfg.NetworkAddressSpace, cfg.NetworkReservedCIDRs))
	var helper ingress.Helper = &ingress.LinuxHelper{Runner: ingress.OSCommandRunner{}, Interface: cfg.IngressInterface}
	if cfg.IngressHelperSocket != "" {
		helper = ingress.UnixClient{Path: cfg.IngressHelperSocket}
	}
	ingressService := &ingress.Service{Sandboxes: store, Networks: store, Leases: store, Intents: store, Helper: helper, GatewayPublicKey: cfg.IngressGatewayPublicKey, Endpoint: cfg.IngressEndpoint}
	if cfg.IngressEndpoint != "" && cfg.IngressGatewayPublicKey != "" && cfg.IngressHelperSocket == "" {
		if helper, ok := ingressService.Helper.(*ingress.LinuxHelper); ok {
			if err := helper.EnsureInterface(ctx); err != nil {
				return fmt.Errorf("initialize ingress interface: %w", err)
			}
		}
	}
	errCh := make(chan error, 3)
	var client *river.Client[pgx.Tx]
	if runsWorkers(cfg.Mode) {
		provider, err := sysbox.NewAuthenticatedProvider(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxAgentID, cfg.SysboxToken)
		if err != nil {
			return err
		}
		provisioner := workflow.NewProvisioner(store, store, store, provider)
		secretStore, err := secret.NewLocalStore(cfg.SecretDirectory, cfg.SecretMasterKey)
		if err != nil {
			return fmt.Errorf("initialize secret store: %w", err)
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
		values := workflow.NewGeneratedValueService(store, secretStore)
		initializer := workflow.NewInitializer(store, store, artifacts, values, ansibleExecutor, cfg.SysboxURL, 3)
		verifier := workflow.NewInitializationVerifier(store, store, artifacts, workflow.NewValueVerifier(guestExecutor), cfg.SysboxURL, 3)
		destroyer := workflow.NewDestroyer(store, store, provider).WithAccessLeases(store).WithAccessHelper(ingressService)
		driver := riverpgxv5.New(store.Pool())
		migrator, err := rivermigrate.New(driver, nil)
		if err != nil {
			return err
		}
		if _, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
			return fmt.Errorf("migrate river: %w", err)
		}
		workers := river.NewWorkers()
		river.AddWorker(workers, jobs.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
		river.AddWorker(workers, jobs.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
		river.AddWorker(workers, jobs.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
		river.AddWorker(workers, &jobs.AccessApplyWorker{Handle: func(ctx context.Context, job core.AccessJob) error {
			return ingressService.ApplyLease(ctx, job.LeaseID)
		}})
		river.AddWorker(workers, &jobs.AccessRevokeWorker{Handle: func(ctx context.Context, job core.AccessJob) error {
			_, err := ingressService.Revoke(ctx, job.LeaseID)
			return err
		}})
		river.AddWorker(workers, jobs.NewDestroyWorker(destroyer.Handle).WithFinalizer(destroyer.FinalizeFailure))
		client, err = river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.WorkerConcurrency}}, Workers: workers})
		if err != nil {
			return err
		}
		dispatcher := jobs.NewDispatcher(store, jobs.NewRiverInserter(client), time.Minute)
		if err := client.Start(parent); err != nil {
			return err
		}
		go dispatchLoop(ctx, dispatcher, errCh)
		go ingressReconcileLoop(ctx, ingressService, errCh)
	}
	var server *http.Server
	if cfg.Mode == "api" || cfg.Mode == "all" {
		server = &http.Server{Addr: cfg.ListenAddress, Handler: cfapi.NewServer(cfapi.Dependencies{Application: app, Sandboxes: store, Destroyer: store, Ingress: ingressService, ProfileStore: store}), ReadHeaderTimeout: 5 * time.Second}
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
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if server != nil {
		if err := server.Shutdown(shutdown); err != nil && runErr == nil {
			runErr = err
		}
	}
	if runsWorkers(cfg.Mode) {
		if err := client.Stop(shutdown); err != nil && runErr == nil {
			runErr = err
		}
	}
	return runErr
}

func ingressReconcileLoop(ctx context.Context, service *ingress.Service, errCh chan<- error) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := service.ReconcileExpired(ctx, 100); err != nil {
				errCh <- fmt.Errorf("reconcile ingress leases: %w", err)
				return
			}
		}
	}
}

func runsWorkers(mode string) bool { return mode == "worker" || mode == "all" }

func dispatchLoop(ctx context.Context, dispatcher *jobs.Dispatcher, errCh chan<- error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := dispatcher.Dispatch(ctx, 100); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("dispatch jobs: %w", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
