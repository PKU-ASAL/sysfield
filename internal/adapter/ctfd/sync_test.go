package ctfd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/stretchr/testify/require"
)

func TestEnsureScenarioRepairsPartialSyncAndKeepsCampaignsSeparate(t *testing.T) {
	challenges := map[int]map[string]any{1: {"id": 1, "name": "old/flag", "connection_info": `{"campaign_id":"old","scenario_revision_id":"rev"}`}}
	flags := map[int][]map[string]any{}
	failFlag := true
	creates, flagCreates := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Token secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/challenges" {
			if r.Method == "GET" {
				rows := []map[string]any{}
				for _, v := range challenges {
					rows = append(rows, v)
				}
				json.NewEncoder(w).Encode(map[string]any{"success": true, "data": rows})
				return
			}
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			creates++
			id := len(challenges) + 1
			body["id"] = id
			challenges[id] = body
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]int{"id": id}})
			return
		}
		if r.URL.Path == "/api/v1/flags" {
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if failFlag {
				failFlag = false
				w.WriteHeader(503)
				return
			}
			flagCreates++
			id := int(body["challenge_id"].(float64))
			flags[id] = append(flags[id], body)
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]int{"id": flagCreates}})
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/challenges/"), "/")
		id, err := strconv.Atoi(parts[0])
		require.NoError(t, err)
		if len(parts) == 2 {
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": flags[id]})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": challenges[id]})
		}
	}))
	defer srv.Close()
	client := ctfd.NewClient(srv.URL, "secret")
	spec := ctfd.ScenarioScoring{CampaignID: "new", RevisionID: "rev", Name: "Example", Description: "Task", BridgeURL: "http://cyberfieldd:39880", Flags: []ctfd.ScoringFlag{{Name: "flag", Value: 100}, {Name: "admin", Value: 250}}}
	_, err := client.EnsureScenario(context.Background(), spec)
	require.Error(t, err)
	mapping, err := client.EnsureScenario(context.Background(), spec)
	require.NoError(t, err)
	require.Len(t, mapping, 2)
	require.NotEqual(t, 1, mapping["flag"])
	require.Equal(t, 2, creates)
	require.Equal(t, 2, flagCreates)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := client.EnsureScenario(context.Background(), spec)
			require.NoError(t, err)
		}()
	}
	wg.Wait()
	require.Equal(t, 2, creates)
	require.Equal(t, 2, flagCreates)
	for name, id := range mapping {
		row := challenges[id]
		require.True(t, strings.HasSuffix(row["name"].(string), "/"+name))
		require.LessOrEqual(t, len([]rune(row["name"].(string))), 80)
		require.Equal(t, "dynamic", row["type"])
		require.Equal(t, "visible", row["state"])
		u, err := url.Parse(flags[id][0]["content"].(string))
		require.NoError(t, err)
		require.Equal(t, "rev", u.Query().Get("scenario"))
		require.Equal(t, name, u.Query().Get("flag"))
		require.Equal(t, "cyberfield", flags[id][0]["type"])
	}
	require.Equal(t, "old/flag", challenges[1]["name"], fmt.Sprint(challenges[1]))
}
