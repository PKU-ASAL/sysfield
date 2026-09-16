package dashboards

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUsageMissingMetricsRemainUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if !strings.Contains(q, `campaign_id="camp"`) {
			t.Errorf("missing campaign filter: %s", q)
		}
		if strings.Contains(q, "sample_success") {
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{"campaign_id":"camp","team_id":"t","assignment_id":"a","generation":"2","container_id":"id","host_id":"h","node":"web"},"value":[1,"0"]}]}}`)
		} else {
			fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
		}
	}))
	defer server.Close()
	rows, err := NewPrometheus(server.URL).Usage(context.Background(), "camp")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].CPUCores != nil || rows[0].MemoryBytes != nil || rows[0].SampleSuccess {
		t.Fatalf("incorrect missing values: %+v", rows)
	}
}
