package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type inventorySession struct{ principal identity.Principal }

func (s inventorySession) AuthenticateSession(context.Context, string, string) (identity.Principal, error) {
	return s.principal, nil
}

type inventoryAssignments struct {
	assignmentquery.Reader
	outcome *campaign.Outcome
}

func (a inventoryAssignments) GetAssignment(_ context.Context, id string) (assignmentquery.Assignment, error) {
	if id == "missing" {
		return assignmentquery.Assignment{}, query.ErrNotFound
	}
	return assignmentquery.Assignment{Assignment: campaign.Assignment{ID: id, CampaignID: "vm-campaign", TeamID: "team-1", ScenarioRevisionID: "sha256:abc123", Generation: 3, Outcome: a.outcome}}, nil
}

func TestMissingReadyTopologyIsNotSuccessfulCleanup(t *testing.T) {
	ready, destroyed := campaign.OutcomeReady, campaign.OutcomeDestroyed
	for _, tc := range []struct {
		name    string
		outcome *campaign.Outcome
		want    int
	}{
		{"pending", nil, http.StatusOK},
		{"destroyed", &destroyed, http.StatusOK},
		{"ready but missing", &ready, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &inventorySource{}
			s := &Server{assignments: inventoryAssignments{outcome: tc.outcome}, observer: inventoryObserver{nil}, inventory: source}
			r := httptest.NewRequest("GET", "/resources", nil)
			r.SetPathValue("assignment_id", "a")
			w := httptest.NewRecorder()
			s.handleAssignmentResources(w, r)
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.Empty(t, source.topology)
			if tc.want == http.StatusOK {
				require.Contains(t, w.Body.String(), `"nodes":[]`)
			}
		})
	}
}

type inventoryObserver struct{ status *campaign.TopologyStatus }

func (o inventoryObserver) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return o.status, nil
}

type inventorySource struct {
	resources []resourceusage.Resource
	err       error
	topology  string
}

func (s *inventorySource) Resources(_ context.Context, topology string) ([]resourceusage.Resource, error) {
	s.topology = topology
	return s.resources, s.err
}

func TestAssignmentInventoryRoutesAndOwnership(t *testing.T) {
	admin := identity.Principal{Kind: identity.User, SubjectID: "operator", Role: "admin"}
	for _, tc := range []struct {
		name            string
		enabled, cookie bool
		principal       identity.Principal
		path            string
		want            int
	}{
		{"default off", false, true, admin, "a", 404},
		{"anonymous", true, false, identity.Principal{}, "a", 401},
		{"contestant", true, true, identity.Principal{Kind: identity.Team, SubjectID: "team-1"}, "a", 403},
		{"missing assignment", true, true, admin, "missing", 404},
		{"admin", true, true, admin, "a", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &inventorySource{resources: []resourceusage.Resource{{Type: "node", Name: "vm", Provider: "firecracker", ExternalID: "vm-stable", Status: "healthy"}}}
			d := Dependencies{Sessions: inventorySession{tc.principal}, Assignments: inventoryAssignments{}, Observer: inventoryObserver{&campaign.TopologyStatus{Phase: campaign.PhaseReady}}}
			if tc.enabled {
				d.Inventory = source
			}
			s := New(d)
			r := httptest.NewRequest("GET", "/v1/assignments/"+tc.path+"/resources", nil)
			if tc.cookie {
				r.AddCookie(&http.Cookie{Name: authentication.UserCookie, Value: "test-session"})
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			require.Equal(t, tc.want, w.Code, w.Body.String())
			if tc.want == 200 {
				expected, err := campaign.DeriveTopologyName("vm-campaign", "team-1", "sha256:abc123", 3)
				require.NoError(t, err)
				require.Equal(t, expected, source.topology)
				require.Contains(t, w.Body.String(), `"external_id":"vm-stable"`)
			} else {
				require.Empty(t, source.topology)
			}
		})
	}
}

func TestInventoryProjectionSupportsDockerAndFirecracker(t *testing.T) {
	for _, provider := range []string{"docker", "firecracker"} {
		resources := []resourceusage.Resource{{Resource: "node.web", Type: "node", Name: "web", Provider: provider, ExternalID: "stable-instance", Status: "healthy"}, {Type: "network", Name: "uplink"}}
		status := &campaign.TopologyStatus{Phase: campaign.PhaseReady, Nodes: []campaign.Node{{Name: "other", Address: "10.0.9.10"}, {Name: "web", Address: "10.0.1.10"}}, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}}
		view := resourceView(resources, status)
		require.Len(t, view, 1)
		require.Equal(t, provider, view[0].Provider)
		require.Equal(t, []string{"10.0.1.10"}, view[0].Addresses)
		require.Equal(t, "ready", view[0].Status)
		for phase, expected := range map[campaign.Phase]string{campaign.PhaseFailed: "failed", campaign.PhaseDestroying: "destroying", campaign.PhaseGone: "destroyed"} {
			status.Phase = phase
			require.Equal(t, expected, resourceView(resources, status)[0].Status)
		}
	}
}

func TestInventoryFailureIsNotEmptyCleanupAndDoesNotLeakProviderErrors(t *testing.T) {
	source := &inventorySource{err: errors.New("secret=/home/operator/private.key pid=123")}
	s := &Server{assignments: inventoryAssignments{}, observer: inventoryObserver{&campaign.TopologyStatus{}}, inventory: source}
	r := httptest.NewRequest("GET", "/resources", nil)
	r.SetPathValue("assignment_id", "a")
	w := httptest.NewRecorder()
	s.handleAssignmentResources(w, r)
	require.Equal(t, 502, w.Code)
	require.NotContains(t, w.Body.String(), "private.key")
	s.observer = inventoryObserver{nil}
	source.topology = ""
	w = httptest.NewRecorder()
	s.handleAssignmentResources(w, r)
	require.Equal(t, 200, w.Code)
	require.Empty(t, source.topology)
	var body struct {
		Nodes []assignmentResource `json:"nodes"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.NotNil(t, body.Nodes)
	require.Empty(t, body.Nodes)
}
