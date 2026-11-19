package httpapi

import (
	"context"
	"errors"
	"net/http"
)

type ObservationHealth struct {
	Enabled                  bool     `json:"enabled"`
	SourceReady              bool     `json:"source_ready"`
	SourceReason             string   `json:"source_reason,omitempty"`
	SourceCheckedAt          string   `json:"source_checked_at,omitempty"`
	ArchiveBytes             int64    `json:"archive_bytes"`
	ArchiveQuotaBytes        int64    `json:"archive_quota_bytes"`
	FilesystemAvailableBytes int64    `json:"filesystem_available_bytes"`
	TimeToFullSeconds        *float64 `json:"time_to_full_seconds,omitempty"`
	SealFailed               bool     `json:"seal_failed"`
	CompressionQueued        int64    `json:"compression_queued"`
	CompressionLeased        int64    `json:"compression_leased"`
	CompressionFailed        int64    `json:"compression_failed"`
	CatalogSealed            int64    `json:"catalog_sealed"`
	CatalogCompressed        int64    `json:"catalog_compressed"`
}
type observationHealthSource func(context.Context) (ObservationHealth, error)

func (s *Server) handleObservationHealth(w http.ResponseWriter, r *http.Request) {
	if s.observationHealth == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("observation health unavailable"))
		return
	}
	health, err := s.observationHealth(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("observation health unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, health)
}
