// Command cyberfield-obs consumes the sensor-owned canonical observation
// archive. Capture and pre-storage subject filtering run inside Tetragon.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	listen := flag.String("listen", ":39893", "consumer diagnostics address")
	base := flag.String("base", defaultBase(), "canonical sensor archive root")
	loki := flag.String("loki-url", os.Getenv("CYBERFIELD_LOKI_URL"), "Loki push URL")
	sensor := flag.String("source-url", os.Getenv("CYBERFIELD_OBSERVATION_SOURCE_URL"), "sensor source diagnostics endpoint")
	flag.Parse()
	if *sensor == "" {
		fmt.Fprintln(os.Stderr, "CYBERFIELD_OBSERVATION_SOURCE_URL is required")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", sourceMetrics(*sensor))
	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, "observation diagnostics unavailable")
			cancel()
		}
	}()
	if url := os.Getenv("CYBERFIELD_URL"); url != "" {
		go referenceLoop(ctx, *base, url, os.Getenv("CYBERFIELD_OBSERVATION_TOKEN_FILE"))
	}
	if *loki != "" {
		go newReplay(*base, *loki).run(ctx)
	}
	<-ctx.Done()
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	_ = server.Shutdown(shutdown)
}
func defaultBase() string {
	if root := os.Getenv("CYBERFIELD_OBS_DIR"); root != "" {
		return root
	}
	if root := os.Getenv("CYBERFIELD_DATA_DIR"); root != "" {
		return filepath.Join(root, "campaigns")
	}
	return "/var/log/sysbox"
}
