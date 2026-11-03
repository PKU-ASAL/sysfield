package dashboards

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHistoryAggregatesBeforePeakAndPreservesGaps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if !strings.Contains(q, `campaign_id="c"`) {
			t.Error(q)
		}
		if r.URL.Path == "/api/v1/query" {
			if r.URL.Query().Get("time") != "60" {
				t.Error("wrong peak time")
			}
			fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			return
		}
		if strings.Contains(q, "rate(") && !strings.HasPrefix(q, "sum(rate(") {
			t.Error("must aggregate before peak")
		}
		fmt.Fprint(w, `{"status":"success","data":{"result":[{"values":[[30,"2"],[60,"5"]]}]}}`)
	}))
	defer server.Close()
	got, err := NewPrometheus(server.URL).UsageHistory(context.Background(), "c", "", "", time.Unix(0, 0), time.Unix(60, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 3 || got.Points[0].CPU != nil || *got.Points[2].CPU != 5 {
		t.Fatalf("bad points: %+v", got.Points)
	}
}
