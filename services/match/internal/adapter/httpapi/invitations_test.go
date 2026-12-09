package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"github.com/stretchr/testify/require"
)

type activationInvitationStore struct{}

func (activationInvitationStore) Invitation(context.Context, string) (enrollment.Invitation, error) {
	return enrollment.Invitation{}, nil
}

func (activationInvitationStore) Activate(context.Context, string, string, string) (enrollment.ActivationRecord, error) {
	return enrollment.ActivationRecord{
		Invitation: enrollment.Invitation{
			CampaignID: "campaign",
			TeamID:     "team",
			Name:       "Team",
			ExpiresAt:  time.Now().Add(time.Hour),
		},
		SessionExpiresAt: time.Now().Add(time.Hour),
	}, nil
}

func (activationInvitationStore) ResetInvitation(context.Context, string, string, string, string) (enrollment.Invitation, error) {
	return enrollment.Invitation{}, nil
}

func TestTeamActivationCreatesBrowserSessionAndReturnsRecoveryToken(t *testing.T) {
	server := &Server{
		origin: "https://example.test",
		invitations: &enrollment.Invitations{
			Store: activationInvitationStore{},
		},
	}
	request := httptest.NewRequest(http.MethodPost, "https://example.test/auth/team/activate", strings.NewReader(`{"invitation":"invite_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`))
	request.Header.Set("Origin", "https://example.test")
	response := httptest.NewRecorder()

	server.handleTeamActivate(response, request)

	require.Equal(t, http.StatusCreated, response.Code)
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == sessionCookie {
			session = cookie
		}
	}
	require.NotNil(t, session)
	require.NotEmpty(t, session.Value)
	require.True(t, session.HttpOnly)
	require.Contains(t, response.Body.String(), `"campaign_id":"campaign"`)
	require.Contains(t, response.Body.String(), `"token":"cf_team_`)
}
