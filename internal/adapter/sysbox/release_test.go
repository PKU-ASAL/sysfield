package sysbox

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
	"time"
)

func TestReleaseTreatsMissingTopologyAsComplete(t *testing.T) {
	deleteCalls := 0
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/cf-missing/destroy" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodDelete {
			deleteCalls++
		}
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}), time.Minute)
	require.NoError(t, client.Release(t.Context(), "cf-missing"))
	require.Zero(t, deleteCalls)
}

func TestReleaseRejectsMalformedEmptyInventory(t *testing.T) {
	deleted := false
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "read HCL file: no such file or directory"})
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"health": map[string]any{"healthy": 0}})
		case http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusOK)
		}
	}), time.Minute)
	require.Error(t, client.Release(t.Context(), "cf-test"))
	require.False(t, deleted)
}

func TestReleaseDoesNotRecoverMissingHCLTextFromServerError(t *testing.T) {
	followupCalls := 0
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			followupCalls++
		}
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "read HCL file: no such file or directory"})
	}), time.Minute)
	require.Error(t, client.Release(t.Context(), "cf-test"))
	require.Zero(t, followupCalls)
}

func TestReleaseMissingHCLChecksInventoryBeforeDelete(t *testing.T) {
	deleted := false
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/cf-test/destroy":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"read HCL file: no such file or directory"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-test/resources":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-test":
			if r.URL.Query().Get("force") != "true" {
				t.Fatal("release metadata cleanup must be explicit")
			}
			deleted = true
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL)
		}
	}), time.Minute)
	if err := client.Release(t.Context(), "cf-test"); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("missing-HCL workspace was not finalized")
	}
}

func TestReleaseUsesPersistedStateWhenResourcesRemain(t *testing.T) {
	destroyCalls := 0
	deleted := false
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			destroyCalls++
			if destroyCalls == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"read HCL file: no such file or directory"}`))
				return
			}
			if r.URL.Query().Get("allow_unsafe_state") != "true" {
				t.Fatal("persisted-state destroy was not requested")
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"resources":[{"resource":"node.web"}]}`))
			return
		}
		deleted = true
		w.WriteHeader(http.StatusOK)
	}), time.Minute)
	if err := client.Release(t.Context(), "cf-test"); err != nil {
		t.Fatal(err)
	}
	if destroyCalls != 2 || !deleted {
		t.Fatalf("destroy calls=%d deleted=%v", destroyCalls, deleted)
	}
}
