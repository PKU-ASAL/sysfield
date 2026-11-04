package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGrafanaAdminEnsuresOrgAndTenantDatasource(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet:
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/orgs":
			_ = json.NewEncoder(w).Encode(map[string]any{"orgId": 7})
		case r.Method == http.MethodPost && r.URL.Path == "/api/datasources":
			require.Equal(t, "7", r.Header.Get("X-Grafana-Org-Id"))
			var body struct {
				Secure map[string]any `json:"secureJsonData"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "match-group-1", body.Secure["httpHeaderValue1"])
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/api/users/lookup":
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/users":
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/api/orgs/7/users":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "Viewer", body["role"])
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	g := &grafanaAdmin{base: server.URL, user: "admin", password: "secret", client: server.Client()}
	id, err := g.Ensure(context.Background(), "match-group-1", "match-group-1", "user-1")
	require.NoError(t, err)
	require.EqualValues(t, 7, id)
	require.Equal(t, []string{"GET /api/orgs/name/match-group-1", "POST /api/orgs", "POST /api/datasources", "GET /api/users/lookup", "POST /api/admin/users", "POST /api/orgs/7/users"}, paths)
}
