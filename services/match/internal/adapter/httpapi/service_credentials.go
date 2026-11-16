package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"io"
	"net/http"
	"strconv"
)

func (s *Server) handleListServiceCredentials(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, errors.New("credential service unavailable"))
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			writeError(w, 400, credentials.ErrInvalidRequest)
			return
		}
	}
	result, err := s.credentials.ListServices(r.Context(), authentication.Principal(r.Context()), credentials.ServiceFilter{CampaignID: r.URL.Query().Get("campaign_id"), After: r.URL.Query().Get("after"), Limit: limit})
	if err != nil {
		if errors.Is(err, credentials.ErrInvalidRequest) {
			writeError(w, 400, err)
		} else {
			writeSecurityError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}
func (s *Server) handleRevokeServiceCredential(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, errors.New("credential service unavailable"))
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, 400, credentials.ErrInvalidRequest)
		return
	}
	err := s.credentials.RevokeService(r.Context(), authentication.Principal(r.Context()), r.PathValue("credential_id"), in.Reason)
	if err != nil {
		if errors.Is(err, credentials.ErrInvalidRequest) {
			writeError(w, 400, err)
		} else {
			writeSecurityError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
