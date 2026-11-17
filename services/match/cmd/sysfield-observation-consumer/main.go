// Command sysfield-observation-consumer consumes the sensor-owned canonical observation
// archive. Capture and pre-storage subject filtering run inside Tetragon.
package main

import (
	"context"
	"flag"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	configenv.MustUseCurrent()
	listen := flag.String("listen", ":39893", "consumer diagnostics address")
	base := flag.String("base", defaultBase(), "canonical sensor archive root")
	state := flag.String("replay-state", os.Getenv("SYSFIELD_OBS_REPLAY_STATE_DIR"), "consumer-owned replay checkpoint directory")
	loki := flag.String("loki-url", os.Getenv("SYSFIELD_LOKI_URL"), "Loki push URL")
	sensor := flag.String("source-url", os.Getenv("SYSFIELD_OBSERVATION_SOURCE_URL"), "sensor source diagnostics endpoint")
	flag.Parse()
	if *sensor == "" || *state == "" {
		fmt.Fprintln(os.Stderr, "SYSFIELD_OBSERVATION_SOURCE_URL and SYSFIELD_OBS_REPLAY_STATE_DIR are required")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	references, push, err := upstreamCredentials(os.Getenv("SYSFIELD_OBSERVATION_LINK_TOKEN"), os.Getenv("SYSFIELD_OBSERVATION_TOKEN_FILE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var delivery *replay
	registry := newTenantRegistry()
	if *loki != "" {
		delivery = newReplay(*base, *loki, registry)
		delivery.pushToken = push
		delivery.stateDir = *state
		delivery.compressedRoot = os.Getenv("SYSFIELD_OBS_COMPRESSED_ROOT")
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", sourceMetrics(*sensor))
	if delivery != nil {
		mux.Handle("GET /replay-metrics", replayMetrics(delivery))
	}
	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, "observation diagnostics unavailable")
			cancel()
		}
	}()
	if url := os.Getenv("SYSFIELD_URL"); url != "" {
		go referenceLoop(ctx, *base, url, references, registry)
	}
	if delivery != nil {
		go delivery.run(ctx)
	}
	<-ctx.Done()
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	_ = server.Shutdown(shutdown)
}
func defaultBase() string {
	if root := os.Getenv("SYSFIELD_OBS_DIR"); root != "" {
		return root
	}
	if root := os.Getenv("SYSFIELD_DATA_DIR"); root != "" {
		return filepath.Join(root, "campaigns")
	}
	return "/var/log/sysbox"
}
