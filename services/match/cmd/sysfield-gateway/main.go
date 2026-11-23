package main

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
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

// archiveReader reads committed archives from this host and, when worker hosts
// are configured, from whichever of them holds the topology.
func archiveReader(cfg config) (observationexport.Reader, error) {
	local := observationexportarchive.NewReader(cfg.archiveRoot).WithCompressedRoot(cfg.compressedRoot)
	if len(cfg.observationWorkers) == 0 {
		return local, nil
	}
	sources := []observationexport.Source{{Name: "local", Reader: local}}
	for _, worker := range cfg.observationWorkers {
		client, err := observationlink.NewClient(worker.URL, worker.Token, nil)
		if err != nil {
			return nil, err
		}
		sources = append(sources, observationexport.Source{Name: worker.Name, Reader: client})
	}
	return observationexport.NewFederated(sources...), nil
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
	archives, err := archiveReader(cfg)
	if err != nil {
		return err
	}
	handler, err := newHandler(authentication.Authenticator{Origin: cfg.authOrigin, Sessions: postgres.NewSecurityStore(pool), Tokens: credentials.New(postgres.NewSecurityStore(pool))}, assignments, cfg.sysfieldURL, cfg.lokiURL, cfg.cursorKey, archives)
	if err != nil {
		return err
	}
	if len(cfg.observationWorkers) > 0 {
		// Worker consumers write here; everything else the gateway serves stays read-only.
		routes := http.NewServeMux()
		routes.Handle("/", handler)
		routes.Handle(ingestPrefix+"/", newIngest(cfg.observationWorkers, assignments, cfg.lokiURL, nil))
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
