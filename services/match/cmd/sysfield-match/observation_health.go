package main

import (
	"context"
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/httpapi"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"os"
	"strings"
	"time"
)

func observationHealth(pool *pgxpool.Pool, sourceURL string) func(context.Context) (httpapi.ObservationHealth, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return func(ctx context.Context) (httpapi.ObservationHealth, error) {
		out := httpapi.ObservationHealth{Enabled: os.Getenv("SYSFIELD_OBSERVATION_EXPECTED") != "false"}
		if !out.Enabled {
			return out, nil
		}
		if strings.TrimSpace(sourceURL) == "" {
			return out, errors.New("source health URL unavailable")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(sourceURL, "/")+"/health", nil)
		if err != nil {
			return out, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return out, err
		}
		defer resp.Body.Close()
		var source struct {
			Ready    bool   `json:"ready"`
			Reason   string `json:"reason"`
			Capacity *struct {
				CheckedAt time.Time `json:"checked_at"`
				Used      int64     `json:"archive_bytes"`
				Quota     int64     `json:"quota_bytes"`
				Available int64     `json:"available_bytes"`
				ETA       *float64  `json:"time_to_full_seconds"`
			} `json:"capacity"`
		}
		if err = json.NewDecoder(resp.Body).Decode(&source); err != nil {
			return out, err
		}
		out.SourceReady = source.Ready
		out.SourceReason = source.Reason
		if source.Capacity != nil {
			out.SourceCheckedAt = source.Capacity.CheckedAt.Format(time.RFC3339)
			out.ArchiveBytes = source.Capacity.Used
			out.ArchiveQuotaBytes = source.Capacity.Quota
			out.FilesystemAvailableBytes = source.Capacity.Available
			out.TimeToFullSeconds = source.Capacity.ETA
		}
		if err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE operation='compress' AND state='queued'),count(*) FILTER(WHERE operation='compress' AND state='leased'),count(*) FILTER(WHERE operation='compress' AND state='failed') FROM observation_maintenance_tasks`).Scan(&out.CompressionQueued, &out.CompressionLeased, &out.CompressionFailed); err != nil {
			return out, err
		}
		if err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE publication_state='sealed'),count(*) FILTER(WHERE publication_state='compressed') FROM observation_segment_catalog`).Scan(&out.CatalogSealed, &out.CatalogCompressed); err != nil {
			return out, err
		}
		return out, nil
	}
}
