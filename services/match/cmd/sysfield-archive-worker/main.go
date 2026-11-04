// sysfield-archive-worker maintains local derived compression only. It never deletes
// canonical evidence or advances remote verification/reclamation state.
package main

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	configenv.MustUseCurrent()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "observation maintenance unavailable")
		os.Exit(1)
	}
}
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	source, output, dsn := os.Getenv("SYSFIELD_OBS_DIR"), os.Getenv("SYSFIELD_ARCHIVE_WORK_DIR"), os.Getenv("SYSFIELD_DATABASE_URL")
	if source == "" || output == "" || dsn == "" {
		return errors.New("maintenance configuration required")
	}
	quota := int64(8 << 30)
	if raw := os.Getenv("SYSFIELD_ARCHIVE_WORK_MAX_BYTES"); raw != "" {
		var err error
		quota, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || quota <= 0 {
			return errors.New("invalid maintenance quota")
		}
	}
	if err := os.MkdirAll(output, 0700); err != nil {
		return err
	}
	disk, err := observationcompression.OpenMaintenance(source, output, quota)
	if err != nil {
		return err
	}
	defer disk.Close()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return err
	}
	worker := obs.Worker{Store: postgres.NewObservationRetentionStore(pool), Source: disk, Owner: "local-compressor"}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var nextDiscovery time.Time
	for {
		if ctx.Err() != nil {
			return nil
		}
		if time.Now().After(nextDiscovery) {
			scan, done := context.WithTimeout(ctx, 2*time.Minute)
			err = worker.Discover(scan)
			done()
			if err != nil {
				log.Print("observation maintenance discovery_failed")
			}
			nextDiscovery = time.Now().Add(time.Minute)
		}
		if err = worker.Step(ctx); err != nil && !errors.Is(err, obs.ErrNoTask) && ctx.Err() == nil {
			log.Print("observation maintenance compression_failed")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
