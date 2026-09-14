package httpapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
)

func (s *Server) ensureScenarioScoring(ctx context.Context, campaignID, revisionID string) error {
	if s.scenarios == nil {
		return fmt.Errorf("scoring: scenario catalog unavailable")
	}
	revision, flags, err := s.scenarios.GetScenario(ctx, revisionID)
	if err != nil {
		return err
	}
	spec := ctfd.ScenarioScoring{CampaignID: campaignID, RevisionID: revisionID, Name: revision.Metadata["name"], Description: revision.Metadata["description"], BridgeURL: "http://cyberfieldd:39880"}
	for _, flag := range flags {
		spec.Flags = append(spec.Flags, ctfd.ScoringFlag{Name: flag.Name, Value: flag.Value})
	}
	_, err = s.ctfd.EnsureScenario(ctx, spec)
	return err
}
func (s *Server) ensureCampaignScoring(ctx context.Context, id string) error {
	if s.ctfd == nil {
		return nil
	}
	detail, err := s.campaigns.GetCampaignDetail(ctx, id)
	if err != nil {
		return err
	}
	for _, sc := range detail.Scenarios {
		if err := s.ensureScenarioScoring(ctx, id, sc.RevisionID); err != nil {
			return err
		}
	}
	return nil
}

// An explicit retry is useful for already-created campaigns and operational recovery.
func (s *Server) handleSyncScoring(w http.ResponseWriter, r *http.Request) {
	if s.ctfd == nil {
		writeError(w, 503, fmt.Errorf("计分服务尚未配置"))
		return
	}
	if err := s.ensureCampaignScoring(r.Context(), r.PathValue("campaign_id")); err != nil {
		writeError(w, 502, fmt.Errorf("计分赛题同步失败，可重试：%w", err))
		return
	}
	writeJSON(w, 200, map[string]bool{"synced": true})
}
