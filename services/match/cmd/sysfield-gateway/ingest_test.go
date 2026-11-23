package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

var workerToken = strings.Repeat("worker-a-link-", 4)

type lokiCall struct {
	path, authorization, tenant, contentType, body string
}

type fakeReferences struct {
	tenants    map[string]string
	err        error
	registered []string
}

func (f *fakeReferences) RegisterObservation(_ context.Context, topology string) (string, error) {
	f.registered = append(f.registered, topology)
	if f.err != nil {
		return "", f.err
	}
	tenant, ok := f.tenants[topology]
	if !ok {
		return "", query.ErrNotFound
	}
	return tenant, nil
}

func ingestFixture(t *testing.T, lokiStatus int) (http.Handler, *[]lokiCall, *fakeReferences) {
	t.Helper()
	calls := &[]lokiCall{}
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*calls = append(*calls, lokiCall{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Scope-OrgID"), r.Header.Get("Content-Type"), string(body)})
		w.WriteHeader(lokiStatus)
	}))
	t.Cleanup(loki.Close)
	references := &fakeReferences{tenants: map[string]string{"cf-lab-g0": "match-1"}}
	workers := []observationlink.Worker{{Name: "worker-a", URL: "http://10.0.0.2:39883", Token: workerToken}}
	return newIngest(workers, references, loki.URL, loki.Client()), calls, references
}

func ingestRequest(h http.Handler, method, path, authorization, tenant, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	if tenant != "" {
		r.Header.Set("X-Scope-OrgID", tenant)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const referencesPath = "/internal/observation-ingest/v1/observations/references"
const pushPath = "/internal/observation-ingest/loki/api/v1/push"

func TestWorkerReferenceGetsItsTenantFromControlPlaneRecords(t *testing.T) {
	h, _, references := ingestFixture(t, 204)
	w := ingestRequest(h, "POST", referencesPath, "Bearer "+workerToken, "", `{"topology":"cf-lab-g0"}`)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"tenant_id":"match-1"}` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if len(references.registered) != 1 || references.registered[0] != "cf-lab-g0" {
		t.Fatalf("%v", references.registered)
	}
}

func TestReferenceForATopologyTheControlPlaneDoesNotKnowIsRefused(t *testing.T) {
	h, _, _ := ingestFixture(t, 204)
	if w := ingestRequest(h, "POST", referencesPath, "Bearer "+workerToken, "", `{"topology":"cf-invented-g0"}`); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestMalformedReferenceNeverReachesTheRecords(t *testing.T) {
	h, _, references := ingestFixture(t, 204)
	for name, body := range map[string]string{"empty": `{}`, "unknown field": `{"topology":"cf-lab-g0","tenant_id":"match-9"}`,
		"not json": `topology=cf-lab-g0`, "oversized": `{"topology":"` + strings.Repeat("x", 8192) + `"}`} {
		if w := ingestRequest(h, "POST", referencesPath, "Bearer "+workerToken, "", body); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", name, w.Code)
		}
	}
	if len(references.registered) != 0 {
		t.Fatalf("registered %v", references.registered)
	}
}

func TestRecordFailureIsNotReportedAsAnUnknownTopology(t *testing.T) {
	h, _, references := ingestFixture(t, 204)
	references.err = errors.New("database down: postgres://user:secret@db")
	w := ingestRequest(h, "POST", referencesPath, "Bearer "+workerToken, "", `{"topology":"cf-lab-g0"}`)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestWorkerEventsAreForwardedToLokiForTheNamedTenant(t *testing.T) {
	h, calls, _ := ingestFixture(t, 204)
	w := ingestRequest(h, "POST", pushPath, "Bearer "+workerToken, "match-1", `{"streams":[]}`)
	if w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	call := (*calls)[0]
	// Loki receives the events and the tenant, never the worker's token.
	if call.path != "/loki/api/v1/push" || call.tenant != "match-1" || call.body != `{"streams":[]}` || call.authorization != "" || call.contentType != "application/json" {
		t.Fatalf("%+v", call)
	}
}

func TestIngestRejectsCallersThatAreNotConfiguredWorkers(t *testing.T) {
	h, calls, references := ingestFixture(t, 204)
	for name, authorization := range map[string]string{"anonymous": "", "wrong": "Bearer " + strings.Repeat("x", 56), "truncated": "Bearer " + workerToken[:40]} {
		for _, path := range []string{referencesPath, pushPath} {
			if w := ingestRequest(h, "POST", path, authorization, "match-1", `{"topology":"cf-lab-g0"}`); w.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s: %d", name, path, w.Code)
			}
		}
	}
	if len(*calls) != 0 || len(references.registered) != 0 {
		t.Fatal("an unauthenticated request had an effect")
	}
}

func TestIngestIsWriteOnlyAndLimitedToTheTwoOperations(t *testing.T) {
	h, calls, references := ingestFixture(t, 204)
	authorization := "Bearer " + workerToken
	for _, c := range []struct{ method, path string }{
		{"GET", pushPath}, {"GET", referencesPath}, {"DELETE", pushPath},
		{"POST", "/internal/observation-ingest/loki/api/v1/query_range"},
		{"GET", "/internal/observation-ingest/loki/api/v1/query_range"},
		{"POST", "/internal/observation-ingest/v1/campaigns"},
		{"POST", "/internal/observation-ingest/loki/api/v1/push/../query"},
	} {
		if w := ingestRequest(h, c.method, c.path, authorization, "match-1", `{"topology":"cf-lab-g0"}`); w.Code/100 == 2 {
			t.Fatalf("%s %s: %d", c.method, c.path, w.Code)
		}
	}
	if len(*calls) != 0 || len(references.registered) != 0 {
		t.Fatalf("an unsupported request had an effect: %+v %v", *calls, references.registered)
	}
}

func TestPushWithoutAWellFormedTenantIsRejected(t *testing.T) {
	h, calls, _ := ingestFixture(t, 204)
	for _, tenant := range []string{"", "a|b", "has space", strings.Repeat("x", 200), "../x"} {
		if w := ingestRequest(h, "POST", pushPath, "Bearer "+workerToken, tenant, `{}`); w.Code != http.StatusBadRequest {
			t.Fatalf("%q: %d", tenant, w.Code)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("a push without a valid tenant reached Loki")
	}
}

func TestLokiFailureIsReportedToTheWorkerSoItRetries(t *testing.T) {
	h, _, _ := ingestFixture(t, 500)
	if w := ingestRequest(h, "POST", pushPath, "Bearer "+workerToken, "match-1", `{}`); w.Code != 500 {
		t.Fatalf("%d", w.Code)
	}
	unreachable := newIngest([]observationlink.Worker{{Name: "worker-a", Token: workerToken}}, &fakeReferences{}, "http://127.0.0.1:1", nil)
	if w := ingestRequest(unreachable, "POST", pushPath, "Bearer "+workerToken, "match-1", `{}`); w.Code != http.StatusBadGateway {
		t.Fatalf("%d", w.Code)
	}
}

func TestGatewayReadsWorkerLinksFromItsEnvironment(t *testing.T) {
	useMasterKey(t)
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	cfg, err := loadConfig()
	if err != nil || len(cfg.observationWorkers) != 0 {
		t.Fatalf("default must be the single-host layout: %v %v", cfg.observationWorkers, err)
	}
	t.Setenv("SYSFIELD_OBSERVATION_WORKERS_JSON", `{"worker-a":{"url":"http://10.0.0.2:39883","token":"`+workerToken+`"}}`)
	cfg, err = loadConfig()
	if err != nil || len(cfg.observationWorkers) != 1 || cfg.observationWorkers[0].Name != "worker-a" {
		t.Fatalf("%v %v", cfg.observationWorkers, err)
	}
	t.Setenv("SYSFIELD_OBSERVATION_WORKERS_JSON", `{"worker-a":{"url":"http://10.0.0.2:39883","token":"short"}}`)
	if _, err = loadConfig(); err == nil {
		t.Fatal("accepted a weak worker token")
	}
}
