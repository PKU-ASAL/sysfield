// Command sysfield-observation-reader serves this host's committed observation
// archive, read-only, to the control plane.
//
// It runs on a worker host next to the Tetragon source that writes the archive.
// It makes no competition decision and holds no control-plane credential: the
// control plane authorizes the user, then reads here with this worker's link
// token. See internal/adapter/observationlink.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
)

type config struct {
	archiveRoot    string
	compressedRoot string
	listen         string
	token          string
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{archiveRoot: getenv("SYSFIELD_OBS_DIR"), compressedRoot: getenv("SYSFIELD_OBS_COMPRESSED_ROOT"),
		listen: getenv("SYSFIELD_OBSERVATION_LINK_LISTEN"), token: getenv("SYSFIELD_OBSERVATION_LINK_TOKEN")}
	if !filepath.IsAbs(cfg.archiveRoot) {
		return config{}, errors.New("SYSFIELD_OBS_DIR must be the absolute archive root")
	}
	if cfg.listen == "" {
		cfg.listen = ":39883"
	}
	// Validated here so a weak token stops the service instead of serving evidence.
	if _, err := observationlink.NewHandler(observationexportarchive.NewReader(cfg.archiveRoot), cfg.token); err != nil {
		return config{}, errors.New("SYSFIELD_OBSERVATION_LINK_TOKEN must be at least 32 characters without whitespace")
	}
	return cfg, nil
}

func newHandler(cfg config) (http.Handler, error) {
	reader := observationexportarchive.NewReader(cfg.archiveRoot).WithCompressedRoot(cfg.compressedRoot)
	return observationlink.NewHandler(reader, cfg.token)
}

func main() {
	configenv.MustUseCurrent()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sysfield-observation-reader:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	handler, err := newHandler(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: cfg.listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- server.Shutdown(shutdown)
	}()
	log.Printf("sysfield-observation-reader serving %s on %s", cfg.archiveRoot, cfg.listen)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return <-done
}
