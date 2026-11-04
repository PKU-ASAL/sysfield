package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestReadyInventoryCannotHideOrMisidentifyNodes(t *testing.T) {
	for _, provider := range []string{"docker", "firecracker"} {
		t.Run(provider, func(t *testing.T) {
			status := &campaign.TopologyStatus{Phase: campaign.PhaseReady, Nodes: []campaign.Node{{Name: "web", Address: "10.240.1.10"}}, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}}
			good := resourceusage.Resource{Type: "node", Name: "web", Provider: provider, ExternalID: "current-instance", Status: "healthy"}
			for _, tc := range []struct {
				name      string
				resources []resourceusage.Resource
				want      int
			}{
				{"empty", nil, 502},
				{"network only", []resourceusage.Resource{{Type: "network", Name: "uplink"}}, 502},
				{"wrong node", []resourceusage.Resource{{Type: "node", Name: "other", Provider: provider, ExternalID: "other", Status: "healthy"}}, 502},
				{"no id", []resourceusage.Resource{{Type: "node", Name: "web", Provider: provider, Status: "healthy"}}, 502},
				{"unknown health", []resourceusage.Resource{{Type: "node", Name: "web", Provider: provider, ExternalID: "current-instance", Status: "unknown"}}, 502},
				{"duplicates", []resourceusage.Resource{good, good}, 502},
				{"complete", []resourceusage.Resource{good}, 200},
			} {
				t.Run(tc.name, func(t *testing.T) {
					s := &Server{assignments: inventoryAssignments{}, observer: inventoryObserver{status}, inventory: &inventorySource{resources: tc.resources}}
					r := httptest.NewRequest(http.MethodGet, "/resources", nil)
					r.SetPathValue("assignment_id", "a")
					w := httptest.NewRecorder()
					s.handleAssignmentResources(w, r)
					require.Equal(t, tc.want, w.Code, w.Body.String())
				})
			}
			status.Phase = campaign.PhaseGone
			s := &Server{assignments: inventoryAssignments{}, observer: inventoryObserver{status}, inventory: &inventorySource{}}
			r := httptest.NewRequest(http.MethodGet, "/resources", nil)
			r.SetPathValue("assignment_id", "a")
			w := httptest.NewRecorder()
			s.handleAssignmentResources(w, r)
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), `"nodes":[]`)
		})
	}
}
