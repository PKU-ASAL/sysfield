package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type policyOpener struct {
	policies []scoring.Policy
	calls    int
}

func (p *policyOpener) Open(_ context.Context, _ string, policies ...scoring.Policy) (campaign.State, error) {
	p.calls++
	p.policies = policies
	return campaign.StateOpen, nil
}
func TestOpenPolicyRequestValidation(t *testing.T) {
	for _, test := range []struct {
		body   string
		status int
	}{
		{"", 200}, {`{"scoring_policy":{"mode":"locked_exponential","minimum_percent":90,"half_life_teams":5}}`, 200},
		{`{"scoring_policy":{"mode":"locked_exponential","minimum_percent":101,"half_life_teams":5}}`, 400},
		{`{"scoring_policy":{"mode":"fixed","half_life_teams":5}}`, 400},
		{`{"scoring_policy":{"mode":"wrong"}}`, 400}, {`{} {}`, 400}, {`{"unexpected":true}`, 400},
	} {
		t.Run(test.body, func(t *testing.T) {
			op := &policyOpener{}
			s := &Server{opener: op}
			req := httptest.NewRequest("POST", "/", strings.NewReader(test.body))
			req.SetPathValue("campaign_id", "c")
			w := httptest.NewRecorder()
			s.handleOpenCampaign(w, req)
			require.Equal(t, test.status, w.Code)
			if test.status != 200 {
				require.Zero(t, op.calls)
			}
		})
	}
}
