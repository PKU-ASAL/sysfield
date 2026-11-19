package httpapi

import (
	"context"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type snapshotStore struct {
	bs.Store
	campaign  string
	principal identity.Principal
	calls     int
}

func (s *snapshotStore) Snapshot(_ context.Context, p identity.Principal, campaign, after string, limit int) (bs.Snapshot, error) {
	s.calls++
	s.campaign, s.principal = campaign, p
	return bs.Snapshot{CampaignID: campaign}, nil
}
func TestBScoreSnapshotRequiresExplicitCampaign(t *testing.T) {
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"?campaign_id=selected", 200}, {"", 400}, {"?campaign_id=", 400},
	} {
		t.Run(tc.query, func(t *testing.T) {
			store := &snapshotStore{}
			s := &Server{bscore: store}
			p := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin", CampaignID: "session-campaign"}
			r := httptest.NewRequest("GET", "/v1/b-score/snapshot"+tc.query, nil)
			r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
			w := httptest.NewRecorder()
			s.handleBScoreSnapshot(w, r)
			require.Equal(t, tc.status, w.Code)
			if tc.status == 200 {
				require.Equal(t, "selected", store.campaign)
				require.Equal(t, p, store.principal)
			} else {
				require.Zero(t, store.calls)
			}
		})
	}
}

func TestContestantBScoreSnapshotIgnoresCampaignQuery(t *testing.T) {
	store := &snapshotStore{}
	s := &Server{bscore: store}
	r := httptest.NewRequest("GET", "/v1/contestant/b-score/snapshot?campaign_id=another", nil)
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{CampaignID: "own", TeamID: "team"}))
	w := httptest.NewRecorder()
	s.handleContestantBScoreSnapshot(w, r)
	require.Equal(t, 200, w.Code)
	require.Equal(t, "own", store.campaign)
}
