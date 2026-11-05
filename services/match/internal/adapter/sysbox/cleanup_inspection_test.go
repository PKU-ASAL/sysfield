package sysbox

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestCleanupInspectionRequiresAuthoritativeCompleteShape(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"absent", `{"resources":[],"active_operations":[],"state_exists":false,"metadata_exists":false}`, false},
		{"missing", `{}`, false},
		{"active", `{"resources":[],"active_operations":[{"id":"run"}],"state_exists":false,"metadata_exists":true}`, false},
		{"null", `{"resources":null,"active_operations":[],"state_exists":false,"metadata_exists":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "/v1/topologies/cf-a/cleanup-inspection", r.URL.Path)
				return protocolResponse(200, tc.body), nil
			})
			r, err := c.InspectResources(context.Background(), "cf-a")
			if tc.ok {
				require.NoError(t, err)
				require.Empty(t, r)
			} else {
				require.Error(t, err)
			}
		})
	}
}
