package observationlink

import (
	"strings"
	"testing"
)

var otherToken = strings.Repeat("worker-b-link-", 4)

func TestWorkersAreParsedInAStableOrder(t *testing.T) {
	workers, err := ParseWorkers(`{"worker-b":{"url":"http://10.0.0.3:39883/","token":"` + otherToken + `"},"worker-a":{"url":"http://10.0.0.2:39883","token":"` + token + `"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 2 || workers[0].Name != "worker-a" || workers[1].Name != "worker-b" || workers[1].URL != "http://10.0.0.3:39883" {
		t.Fatalf("%+v", workers)
	}
}

func TestNoWorkersIsTheSingleHostLayout(t *testing.T) {
	for _, raw := range []string{"", "  ", "{}"} {
		workers, err := ParseWorkers(raw)
		if err != nil || len(workers) != 0 {
			t.Fatalf("%q: %v %v", raw, workers, err)
		}
	}
}

func TestMalformedWorkerSettingsAreRejectedWithoutEchoingSecrets(t *testing.T) {
	for name, raw := range map[string]string{
		"not json":         `{"worker-a":`,
		"weak token":       `{"worker-a":{"url":"http://10.0.0.2:39883","token":"TOPSECRET"}}`,
		"credentials":      `{"worker-a":{"url":"http://u:TOPSECRET@10.0.0.2:39883","token":"` + token + `"}}`,
		"unknown field":    `{"worker-a":{"url":"http://10.0.0.2:39883","token":"` + token + `","extra":"TOPSECRET"}}`,
		"shared token":     `{"worker-a":{"url":"http://10.0.0.2:39883","token":"` + token + `"},"worker-b":{"url":"http://10.0.0.3:39883","token":"` + token + `"}}`,
		"shared url":       `{"worker-a":{"url":"http://10.0.0.2:39883","token":"` + token + `"},"worker-b":{"url":"http://10.0.0.2:39883","token":"` + otherToken + `"}}`,
		"empty name":       `{"":{"url":"http://10.0.0.2:39883","token":"` + token + `"}}`,
		"non-plain origin": `{"worker-a":{"url":"http://10.0.0.2:39883/x?y=1","token":"` + token + `"}}`,
	} {
		_, err := ParseWorkers(raw)
		if err == nil || strings.Contains(err.Error(), "TOPSECRET") || strings.Contains(err.Error(), token) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestOnlyAConfiguredWorkerTokenIdentifiesAWorker(t *testing.T) {
	workers, _ := ParseWorkers(`{"worker-a":{"url":"http://10.0.0.2:39883","token":"` + token + `"},"worker-b":{"url":"http://10.0.0.3:39883","token":"` + otherToken + `"}}`)
	identify := Identify(workers)
	for header, want := range map[string]string{"Bearer " + token: "worker-a", "Bearer " + otherToken: "worker-b",
		"Bearer " + token[:31]: "", "Bearer " + token + "x": "", token: "", "": "", "Basic " + token: ""} {
		if got, ok := identify(header); got != want || ok != (want != "") {
			t.Fatalf("%q: got %q %v", header, got, ok)
		}
	}
	if _, ok := Identify(nil)("Bearer " + token); ok {
		t.Fatal("a token was accepted with no workers configured")
	}
}
