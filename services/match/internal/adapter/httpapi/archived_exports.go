package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/archivedexport"
)

type archivedExportStore interface {
	Create(context.Context, string, string) (archivedexport.Job, error)
	List(context.Context, string) ([]archivedexport.Job, error)
	Get(context.Context, string) (archivedexport.Job, error)
	IssueDownloadToken(context.Context, string) (string, time.Time, error)
	OpenArtifact(context.Context, string, string) (*os.File, archivedexport.Job, error)
}

func (s *Server) handleListArchivedExports(w http.ResponseWriter, r *http.Request) {
	if s.archivedExports == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export unavailable"))
		return
	}
	jobs, err := s.archivedExports.List(r.Context(), r.PathValue("campaign_id"))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export list unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"exports": jobs})
}

func (s *Server) handleCreateArchivedExport(w http.ResponseWriter, r *http.Request) {
	if s.archivedExports == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export unavailable"))
		return
	}
	actor, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	job, err := s.archivedExports.Create(r.Context(), r.PathValue("campaign_id"), actor.User.ID)
	if err != nil {
		writeError(w, http.StatusConflict, errors.New("campaign is not archived with complete cleanup"))
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleGetArchivedExport(w http.ResponseWriter, r *http.Request) {
	if s.archivedExports == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export unavailable"))
		return
	}
	job, err := s.archivedExports.Get(r.Context(), r.PathValue("export_id"))
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("export unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleIssueArchivedExportToken(w http.ResponseWriter, r *http.Request) {
	if s.archivedExports == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export unavailable"))
		return
	}
	if _, ok := s.requireBrowserWrite(w, r); !ok {
		return
	}
	token, expires, err := s.archivedExports.IssueDownloadToken(r.Context(), r.PathValue("export_id"))
	if err != nil {
		writeError(w, http.StatusConflict, errors.New("export is not ready"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_at": expires})
}

func (s *Server) handleDownloadArchivedExport(w http.ResponseWriter, r *http.Request) {
	if s.archivedExports == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("archive export unavailable"))
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == r.Header.Get("Authorization") {
		writeError(w, http.StatusUnauthorized, errors.New("download credential required"))
		return
	}
	f, job, err := s.archivedExports.OpenArtifact(r.Context(), r.PathValue("export_id"), token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, errors.New("download credential invalid or artifact unavailable"))
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", `"`+*job.ArtifactSHA256+`"`)
	w.Header().Set("Content-Disposition", `attachment; filename="sysfield-`+job.CampaignID+`-`+job.ID+`.zip"`)
	w.Header().Set("Content-Type", "application/zip")
	http.ServeContent(w, r, "", job.CreatedAt, f)
}
