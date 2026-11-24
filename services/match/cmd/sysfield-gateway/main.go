package main

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/archivedexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Command sysfield-gateway is the agent-facing capability gateway: the single
// controlled entry point through which a contestant agent reaches platform
// services. It authenticates the contestant token, authorizes the request
// against assignment ownership, and reverse-proxies read-only requests to the
// upstream. P0 proxies observations reads only; access/scoreboard and LLM
// egress are later phases (docs/design/agent-access-gateway.md).
func main() {
	configenv.MustUseCurrent()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sysfield-gateway:", err)
		os.Exit(1)
	}
}

// localArchive reads committed archives from this host. Worker hosts are added by liveObservation.
func localArchive(cfg config) observationexport.Reader {
	return observationexportarchive.NewReader(cfg.archiveRoot).WithCompressedRoot(cfg.compressedRoot)
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.databaseURL)
	if err != nil {
		return fmt.Errorf("open postgres pool: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	exportWorker := archivedexport.New(pool, cfg.archiveRoot, os.Getenv("SYSFIELD_EXPORT_ROOT")).WithArtifactOwner(0, 10001).WithCompressedRoot(cfg.compressedRoot)
	go exportWorker.Run(ctx)

	assignments := postgres.NewAssignmentRepository(pool)
	// The observation links come from the database registry when it holds workers, else from the environment
	// variable as before. In database mode they follow the registry while the gateway runs.
	workerStore, err := postgres.NewWorkerStore(pool, cfg.masterKey)
	if err != nil {
		return err
	}
	links, tableMode, epoch, err := observationLinks(ctx, workerStore, cfg)
	if err != nil {
		return err
	}
	archives, err := newLiveObservation(localArchive(cfg), links)
	if err != nil {
		return err
	}
	if tableMode {
		go followRegistry(ctx, workerStore, archives, epoch, 5*time.Second)
	}
	handler, err := newHandler(authentication.Authenticator{Origin: cfg.authOrigin, Sessions: postgres.NewSecurityStore(pool), Tokens: credentials.New(postgres.NewSecurityStore(pool))}, assignments, cfg.sysfieldURL, cfg.lokiURL, cfg.cursorKey, archives)
	if err != nil {
		return err
	}
	if len(links) > 0 || tableMode {
		// Worker consumers write here; everything else the gateway serves stays read-only.
		routes := http.NewServeMux()
		routes.Handle("/", handler)
		routes.Handle(ingestPrefix+"/", newIngestIdentified(archives.Identify, assignments, cfg.lokiURL, nil))
		handler = routes
	}

	httpServer := &http.Server{Addr: cfg.listenAddr, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, Handler: handler}

	errCh := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		errCh <- httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("sysfield-gateway listening on %s, proxying observations to %s", cfg.listenAddr, cfg.sysfieldURL)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return <-errCh
}

// observationLinks returns the observation links to start with, whether the database registry is the source,
// and the epoch it was read at.
func observationLinks(ctx context.Context, store *postgres.WorkerStore, cfg config) ([]observationlink.Worker, bool, int64, error) {
	snap, err := store.Snapshot(ctx)
	if errors.Is(err, postgres.ErrWorkerSecrets) {
		return nil, false, 0, err
	}
	if workerregistry.DatabaseMode(os.Getenv) {
		// The registry table is the only source from the first start, however few workers it holds: the links
		// follow it, and an unreadable table (the api has not migrated yet) is an empty set at epoch 0.
		if err != nil {
			log.Printf("worker registry: not readable yet (%v); following it from an empty set", err)
			return nil, true, 0, nil
		}
		links, perr := observationlink.ParseWorkers(snap.ObservationJSON())
		return links, true, snap.Epoch, perr
	}
	if err != nil {
		// The table may not exist yet (the api migrates the database): use the environment variable, as before.
		log.Printf("worker registry: not readable yet (%v); using SYSFIELD_OBSERVATION_WORKERS_JSON", err)
		return cfg.observationWorkers, false, 0, nil
	}
	if len(snap.Entries) == 0 {
		return cfg.observationWorkers, false, 0, nil
	}
	links, err := observationlink.ParseWorkers(snap.ObservationJSON())
	return links, true, snap.Epoch, err
}
