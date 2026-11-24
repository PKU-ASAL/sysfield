package subnetinventory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAllRuntimeHostsExcludeOccupiedSubnets(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`["10.204.0.0/24","172.17.0.0/16"]`))
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`["10.204.2.0/23","10.204.0.0/24","fd00::/64"]`))
	}))
	defer second.Close()
	raw, _ := json.Marshal([]string{first.URL, second.URL})
	c, err := New(string(raw))
	require.NoError(t, err)
	indexes, err := c.ExcludedIndexes(context.Background())
	require.NoError(t, err)
	require.Equal(t, []int{0, 2, 3}, indexes)
}

func TestPartialOrInvalidInventoryNeverAllocates(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `["not-a-prefix"]`, `[] trailing`} {
		t.Run(body, func(t *testing.T) {
			good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`["10.204.1.0/24"]`)) }))
			defer good.Close()
			bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer bad.Close()
			raw, _ := json.Marshal([]string{good.URL, bad.URL})
			c, err := New(string(raw))
			require.NoError(t, err)
			indexes, err := c.ExcludedIndexes(context.Background())
			require.Error(t, err)
			require.Nil(t, indexes)
		})
	}
}

func TestInventoryFailureAndRedirectRemainErrors(t *testing.T) {
	for _, code := range []int{302, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1/")
			w.WriteHeader(code)
		}))
		raw, _ := json.Marshal([]string{server.URL})
		c, err := New(string(raw))
		require.NoError(t, err)
		indexes, err := c.ExcludedIndexes(context.Background())
		require.ErrorContains(t, err, "status")
		require.Nil(t, indexes)
		server.Close()
	}
}

func TestInventoryConfigurationAndCancellation(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{}`, `["file:///tmp/inventory"]`, `["http://user:secret@host/"]`, `["http://host/?token=secret"]`, `["http://host/#fragment"]`, `["http://host/","http://host/"]`} {
		_, err := New(raw)
		require.Error(t, err)
	}
	c, err := New("")
	require.NoError(t, err)
	require.Equal(t, []source{{url: "http://resource-exporter:39892/network-subnets"}}, c.sources)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	indexes, err := c.ExcludedIndexes(ctx)
	require.Error(t, err)
	require.Nil(t, indexes)
}

func TestAnEmptyInventoryExcludesNothingAndTakesTheFirstSourceLater(t *testing.T) {
	c := NewEmpty()
	indexes, err := c.ExcludedIndexes(context.Background())
	require.NoError(t, err)
	require.Empty(t, indexes)
	require.NoError(t, c.Replace(`["http://10.0.0.2:39892/network-subnets"]`))
	require.Len(t, c.sources, 1)
}

func TestANamedSourceThatDoesNotAnswerIsReportedByNameAndAnUnnamedOneStaysMandatory(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`["10.204.1.0/24"]`)) }))
	defer up.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	downURL := down.URL
	down.Close()

	named, err := New(`{"worker-a":"` + up.URL + `","worker-b":"` + downURL + `"}`)
	require.NoError(t, err)
	indexes, unreachable, err := named.Read(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"worker-b"}, unreachable)
	require.Equal(t, []int{1}, indexes, "what the answering worker holds is still excluded")
	_, err = named.ExcludedIndexes(context.Background())
	require.Error(t, err, "the strict reading still refuses a partial inventory")

	unnamed, err := New(`["` + up.URL + `","` + downURL + `"]`)
	require.NoError(t, err)
	_, _, err = unnamed.Read(context.Background())
	require.Error(t, err, "a source with no name can never be excused")
}

func TestNamedConfigurationIsValidatedLikeTheListAndReplaceKeepsTheOldOnFailure(t *testing.T) {
	for _, raw := range []string{`{"":"http://h/"}`, `{"a":"file:///x"}`, `{"a":"http://h/","b":"http://h/"}`} {
		_, err := New(raw)
		require.Error(t, err, raw)
	}
	c, err := New(`{"worker-a":"http://a/"}`)
	require.NoError(t, err)
	require.Error(t, c.Replace(`{"worker-a":"nonsense"}`))
	require.Equal(t, []source{{name: "worker-a", url: "http://a/"}}, c.sources)
}
