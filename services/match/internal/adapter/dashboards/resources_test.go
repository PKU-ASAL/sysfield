package dashboards

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResourcesMissingMetricsRemainNull(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer server.Close()
	values, err := NewPrometheus(server.URL).Resources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cpu_percent", "memory_percent", "sla_percent"} {
		v, ok := values[key]
		if !ok || v != nil {
			t.Fatalf("missing metric %s must be null", key)
		}
	}
}
