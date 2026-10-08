package observationsource

import (
	"context"
	"errors"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrequeueDropsOnlyVerifiedUnownedNamespace(t *testing.T) {
	g := identityGate{}
	id := strings.Repeat("a", 64)
	g.publish([]gateIdentity{{id, 99, false}}, time.Now().Add(time.Second))
	require.False(t, g.allow(Subject{DockerID: id[:31], PIDNamespace: 99}))
	require.True(t, g.allow(Subject{DockerID: id[:31], PIDNamespace: 100}))
	require.True(t, g.allow(Subject{}))
	g.publish([]gateIdentity{{id, 99, true}}, time.Now().Add(time.Second))
	require.True(t, g.allow(Subject{DockerID: id, PIDNamespace: 99}))
	g.invalidate()
	require.True(t, g.allow(Subject{DockerID: id, PIDNamespace: 99}))
}
func TestPrequeueExpiryAndAmbiguityFailOpen(t *testing.T) {
	g := identityGate{}
	id := strings.Repeat("a", 64)
	g.publish([]gateIdentity{{id, 99, false}}, time.Now().Add(-time.Second))
	require.True(t, g.allow(Subject{DockerID: id, PIDNamespace: 99}))
	other := id[:63] + "b"
	g.publish([]gateIdentity{{id, 99, false}, {other, 99, true}}, time.Now().Add(time.Second))
	require.True(t, g.allow(Subject{DockerID: id[:31], PIDNamespace: 99}))
	require.True(t, g.allow(Subject{DockerID: id, PIDNamespace: 99}))
	require.True(t, g.allow(Subject{DockerID: other, PIDNamespace: 99}))
}

func TestPrequeueHostNamespaceAndInventoryFailureNeverExclude(t *testing.T) {
	g := identityGate{}
	id := strings.Repeat("a", 64)
	g.publish([]gateIdentity{{id, 99, false}}, time.Now().Add(time.Second))
	require.True(t, g.allow(Subject{DockerID: id, PIDNamespace: 99, IsHost: true}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	called := make(chan struct{})
	go g.run(ctx, func(context.Context) ([]gateIdentity, error) {
		close(called)
		return nil, errors.New("inventory failed")
	})
	<-called
	require.Eventually(t, func() bool { return g.allow(Subject{DockerID: id, PIDNamespace: 99}) }, time.Second, time.Millisecond)
}
func TestGateInventoryRequiresCompleteValidatedIdentities(t *testing.T) {
	id := strings.Repeat("a", 64)
	bad := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			fmt.Fprintf(w, `[{"Id":%q}]`, id)
			return
		}
		if bad {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"Id":%q,"Config":{"Labels":{}},"State":{"Pid":42}}`, id)
	}))
	defer server.Close()
	items, e := loadGateIdentities(t.Context(), server.Client(), server.URL, func(int64) (string, error) { return "pid:[99]", nil })
	require.NoError(t, e)
	require.Len(t, items, 1)
	require.False(t, items[0].owned)
	bad = true
	_, e = loadGateIdentities(t.Context(), server.Client(), server.URL, func(int64) (string, error) { return "pid:[99]", nil })
	require.Error(t, e)
}
func TestGateConcurrentSnapshotReplacement(t *testing.T) {
	g := identityGate{}
	id := strings.Repeat("a", 64)
	var group sync.WaitGroup
	group.Add(2)
	go func() {
		defer group.Done()
		for i := 0; i < 100; i++ {
			g.publish([]gateIdentity{{id, 99, i%2 == 0}}, time.Now().Add(time.Second))
			g.invalidate()
		}
	}()
	go func() {
		defer group.Done()
		for i := 0; i < 1000; i++ {
			g.allow(Subject{DockerID: id, PIDNamespace: 99})
		}
	}()
	group.Wait()
}

func TestSharedNamespaceCannotExcludeEitherContainer(t *testing.T) {
	g := identityGate{}
	unowned := strings.Repeat("a", 64)
	owned := strings.Repeat("b", 64)
	g.publish([]gateIdentity{{unowned, 99, false}, {owned, 99, true}}, time.Now().Add(time.Second))
	require.True(t, g.allow(Subject{DockerID: unowned, PIDNamespace: 99}))
	require.True(t, g.allow(Subject{DockerID: owned, PIDNamespace: 99}))
}
func TestInventoryRejectsTrailingAndOversizedInspect(t *testing.T) {
	id := strings.Repeat("a", 64)
	valid := fmt.Sprintf(`{"Id":%q,"Config":{"Labels":null},"State":{"Pid":42}}`, id)
	for _, body := range []string{valid + `{"ignored":true}`, valid + strings.Repeat(" ", 1<<20)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		_, e := inspectContainerDetails(t.Context(), server.Client(), server.URL, id)
		require.Error(t, e)
		server.Close()
	}
}

func TestInspectMissingOwnershipFieldsIsNotUnlabelled(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, body := range []string{fmt.Sprintf(`{"Id":%q,"State":{"Pid":42}}`, id), fmt.Sprintf(`{"Id":%q,"Config":{},"State":{"Pid":42}}`, id), fmt.Sprintf(`{"Id":%q,"Config":{"Labels":null}}`, id)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		_, e := inspectContainerDetails(t.Context(), server.Client(), server.URL, id)
		require.Error(t, e)
		server.Close()
	}
}
