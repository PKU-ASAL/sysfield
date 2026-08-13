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
	"github.com/pku-asal/cyberfield/internal/adapter/sysbox"
	cfapi "github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	"github.com/pku-asal/cyberfield/internal/infra/config"
	"github.com/pku-asal/cyberfield/internal/infra/jobs"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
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
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	app := workflow.NewServiceWithArtifacts(store, store, artifact.NewLocalStore(cfg.ArtifactDirectory))
	errCh := make(chan error, 3)
	var client *river.Client[pgx.Tx]
	if cfg.Mode == "worker" || cfg.Mode == "all" {
		provider, err := sysbox.NewProvider(cfg.SysboxURL, &http.Client{Timeout: cfg.HTTPTimeout}, cfg.SysboxAgentID)
		if err != nil {
			return err
		}
		provisioner := workflow.NewProvisioner(store, store, provider)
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
		client, err = river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.WorkerConcurrency}}, Workers: workers})
		if err != nil {
			return err
		}
		dispatcher := jobs.NewDispatcher(store, jobs.NewRiverInserter(client), time.Minute)
		if err := client.Start(parent); err != nil {
			return err
		}
		go dispatchLoop(ctx, dispatcher, errCh)
	}
	var server *http.Server
	if cfg.Mode == "api" || cfg.Mode == "all" {
		server = &http.Server{Addr: cfg.ListenAddress, Handler: cfapi.NewServer(cfapi.Dependencies{Application: app, Sandboxes: store}), ReadHeaderTimeout: 5 * time.Second}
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
	if cfg.Mode == "worker" || cfg.Mode == "all" {
		if err := client.Stop(shutdown); err != nil && runErr == nil {
			runErr = err
		}
	}
	return runErr
}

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
