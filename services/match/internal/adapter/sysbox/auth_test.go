package sysbox

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthenticatedRuntimeCapabilities(t *testing.T) {
	const token = "fixture-sysbox-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"protocol":"cyberfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true,"claim_replay":true,"cleanup_receipt_protocol":1,"run_error_protocol":1}`))
	}))
	defer server.Close()
	client, err := NewClientWithToken(server.URL, token)
	require.NoError(t, err)
	require.NoError(t, client.CheckRuntimeCapabilities(t.Context()))
}

func TestSysboxTokenValidationAndEmptyCompatibility(t *testing.T) {
	for _, token := range []string{"bad token", "bad\r\nheader", "bad\tvalue", "秘密"} {
		_, err := NewClientWithToken("http://sysbox.invalid", token)
		require.Error(t, err)
		require.NotContains(t, err.Error(), token)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Empty(t, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	client, err := NewClient(server.URL)
	require.NoError(t, err)
	_, err = client.Observe(t.Context(), "not-present")
	require.NoError(t, err)
}

func TestSysboxAuthenticatedClientRejectsRedirects(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect destination was contacted")
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	client, err := NewClientWithToken(source.URL, "fixture-token")
	require.NoError(t, err)
	require.Error(t, client.CheckRuntimeCapabilities(t.Context()))
}

func TestSysboxAuthenticatedClientUsesTokenForWrites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
		require.Empty(t, r.URL.RawQuery)
		require.Equal(t, http.MethodPost, r.Method)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"revision":"revision-test"}`))
	}))
	defer server.Close()
	client, err := NewClientWithToken(server.URL, "fixture-token")
	require.NoError(t, err)
	_, err = client.Publish(t.Context(), map[string][]byte{})
	require.NoError(t, err)
}
