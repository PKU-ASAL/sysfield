package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeDocker(networks string) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/networks" {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(networks)), Header: http.Header{}}, nil
	})}
}

func status(h http.Handler, path string) (int, string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code, strings.TrimSpace(w.Body.String())
}

const twoNetworks = `[{"IPAM":{"Config":[{"Subnet":"172.28.5.9/24"}]}},{"IPAM":{"Config":[{"Subnet":"10.9.0.0/16"},{"Subnet":""}]}}]`

func ok(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
}

// A worker host has no control-plane database: it reports the subnets its own
// Docker engine occupies and nothing that would need assignment records.
func TestWorkerHostServesOnlyItsSubnetInventory(t *testing.T) {
	h := newHandler(fakeDocker(twoNetworks), ok("expected"), nil)
	if code, body := status(h, "/network-subnets"); code != 200 || body != `["172.28.5.0/24","10.9.0.0/16"]` {
		t.Fatalf("subnets: %d %s", code, body)
	}
	for _, path := range []string{"/metrics", "/runtime-metrics"} {
		if code, _ := status(h, path); code != http.StatusNotFound {
			t.Fatalf("%s must not exist without the control database, got %d", path, code)
		}
	}
	if code, _ := status(h, "/observation-config"); code != 200 {
		t.Fatalf("observation expectation is host-local, got %d", code)
	}
}

func TestControlHostAlsoServesAssignmentMetrics(t *testing.T) {
	h := newHandler(fakeDocker(twoNetworks), ok("expected"), &controlEndpoints{runtime: ok("runtime"), usage: ok("usage")})
	for path, want := range map[string]string{"/runtime-metrics": "runtime", "/metrics": "usage", "/observation-config": "expected"} {
		if code, body := status(h, path); code != 200 || body != want {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
}

func TestSubnetInventoryFailsClosed(t *testing.T) {
	for name, networks := range map[string]string{"unavailable": `null`, "invalid subnet": `[{"IPAM":{"Config":[{"Subnet":"not-a-cidr"}]}}]`} {
		if code, _ := status(newHandler(fakeDocker(networks), ok(""), nil), "/network-subnets"); code != http.StatusServiceUnavailable {
			t.Fatalf("%s: got %d", name, code)
		}
	}
}

func TestNonReadMethodsAreRejected(t *testing.T) {
	w := httptest.NewRecorder()
	newHandler(fakeDocker(twoNetworks), ok(""), nil).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/network-subnets", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("got %d", w.Code)
	}
}
