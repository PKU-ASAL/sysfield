package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type portalPackageAssignments struct {
	assignmentStub
	rows []assignmentquery.Assignment
}

func (p portalPackageAssignments) ListAssignmentsForTeam(context.Context, string, string) ([]assignmentquery.Assignment, error) {
	return p.rows, nil
}

type portalPackageCampaign struct {
	campaignquery.Reader
	campaign campaign.Campaign
}

func (p portalPackageCampaign) GetCampaignDetail(context.Context, string) (campaignquery.Detail, error) {
	return campaignquery.Detail{Campaign: p.campaign}, nil
}

type portalCredentialRepository struct {
	created credentials.Token
	hash    string
	revokes []string
}

func (r *portalCredentialRepository) Create(_ context.Context, _ identity.Principal, token credentials.Token, hash string) error {
	r.created, r.hash = token, hash
	return nil
}

func (*portalCredentialRepository) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, identity.ErrUnauthenticated
}

func (*portalCredentialRepository) List(context.Context, identity.Principal, string) ([]credentials.Token, error) {
	return nil, nil
}

func (r *portalCredentialRepository) Revoke(_ context.Context, _ identity.Principal, id string) error {
	r.revokes = append(r.revokes, id)
	return nil
}

func portalPackageServer(now time.Time, rows []assignmentquery.Assignment, state campaign.State, closeAt time.Time, repo *portalCredentialRepository) *Server {
	return &Server{
		assignments: portalPackageAssignments{rows: rows},
		campaigns: portalPackageCampaign{campaign: campaign.Campaign{
			ID:            "campaign-1",
			State:         state,
			WindowOpenAt:  now.Add(-time.Hour),
			WindowCloseAt: closeAt,
		}},
		credentials: credentials.New(repo),
		origin:      "https://portal.example.test",
	}
}

func portalPackageRequest() *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/v1/contestant/portal-package", nil)
	return request.WithContext(authentication.WithPrincipal(request.Context(), identity.Principal{
		Kind:       identity.User,
		SubjectID:  "user-1",
		CampaignID: "campaign-1",
		TeamID:     "red-team",
	}))
}

func TestHandlePortalPackageIssuesCredentialAndReturnsSelfContainedZip(t *testing.T) {
	now := time.Now()
	repo := &portalCredentialRepository{}
	server := portalPackageServer(now, []assignmentquery.Assignment{{
		Assignment: campaign.Assignment{ID: "assignment-1", CampaignID: "campaign-1", RedTeamID: "red-team"},
	}}, campaign.StateOpen, now.Add(time.Hour), repo)
	response := httptest.NewRecorder()

	server.handlePortalPackage(response, portalPackageRequest())

	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	var result portalPackageResult
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, authorization.ContestantPortalScopes, repo.created.Principal.Scopes)
	require.Equal(t, identity.Bounds{CampaignID: "campaign-1", TeamID: "red-team"}, repo.created.Principal.Bounds)
	require.Equal(t, identity.User, result.Credential.Principal.Kind)

	files := decodePortalPackageZip(t, result.BundleZipBase64)
	env := files[".env"]
	require.Contains(t, env, "SYSFIELD_BASE_URL=https://portal.example.test")
	raw := envValue(env, "SYSFIELD_PORTAL_TOKEN")
	require.True(t, strings.HasPrefix(raw, "cf_"))
	require.Equal(t, repo.hash, credentials.Hash(raw))
	require.Contains(t, files["AGENTS.md"], "sysfield-portal-ops")
	require.Contains(t, files["skills/sysfield-portal-ops/scripts/sysfield_portal.py"], "SYSFIELD_PORTAL_TOKEN")
}

func TestHandlePortalPackageRejectsTeamsWithoutARedSeatOrOpenWindow(t *testing.T) {
	now := time.Now()
	red := []assignmentquery.Assignment{{
		Assignment: campaign.Assignment{ID: "assignment-1", CampaignID: "campaign-1", RedTeamID: "red-team"},
	}}
	for _, tc := range []struct {
		name    string
		rows    []assignmentquery.Assignment
		state   campaign.State
		closeAt time.Time
		want    int
	}{
		{
			name:    "blue seat only",
			rows:    []assignmentquery.Assignment{{Assignment: campaign.Assignment{ID: "assignment-1", CampaignID: "campaign-1", BlueTeamID: "red-team"}}},
			state:   campaign.StateOpen,
			closeAt: now.Add(time.Hour),
			want:    http.StatusForbidden,
		},
		{
			name: "retired red seat",
			rows: []assignmentquery.Assignment{{
				Assignment: campaign.Assignment{ID: "assignment-1", CampaignID: "campaign-1", RedTeamID: "red-team", Retired: true},
			}},
			state:   campaign.StateOpen,
			closeAt: now.Add(time.Hour),
			want:    http.StatusForbidden,
		},
		{
			name:    "closed campaign",
			rows:    red,
			state:   campaign.StateClosed,
			closeAt: now.Add(time.Hour),
			want:    http.StatusConflict,
		},
		{
			name:    "window elapsed",
			rows:    red,
			state:   campaign.StateOpen,
			closeAt: now.Add(-time.Minute),
			want:    http.StatusConflict,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &portalCredentialRepository{}
			server := portalPackageServer(now, tc.rows, tc.state, tc.closeAt, repo)
			response := httptest.NewRecorder()

			server.handlePortalPackage(response, portalPackageRequest())

			require.Equal(t, tc.want, response.Code)
			require.Empty(t, repo.created.ID)
			require.Empty(t, repo.revokes)
		})
	}
}

func decodePortalPackageZip(t *testing.T, encoded string) map[string]string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	files := map[string]string{}
	for _, entry := range archive.File {
		reader, err := entry.Open()
		require.NoError(t, err)
		content, readErr := io.ReadAll(reader)
		require.NoError(t, reader.Close())
		require.NoError(t, readErr)
		files[entry.Name] = string(content)
	}
	return files
}

func envValue(env, key string) string {
	prefix := key + "="
	for _, line := range strings.Split(env, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	return ""
}
