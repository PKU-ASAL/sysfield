package httpapi

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	"testing"
	"time"
)

func TestLatencyOnlyAveragesSuccessfulSamples(t *testing.T) {
	fast, slow, failed := 100.0, 200.0, 9000.0
	got := buildSlaService([]dashboards.Sample{{T: 1, Up: true, ResponseMS: &fast}, {T: 2, Up: false, ResponseMS: &failed}, {T: 3, Up: true, ResponseMS: &slow}}, time.Second)
	if got.AverageResponseMS == nil || *got.AverageResponseMS != 150 {
		t.Fatalf("average: %v", got.AverageResponseMS)
	}
	if got.Uptime != 2.0/3 {
		t.Fatal(got.Uptime)
	}
	if buildSlaService(nil, time.Second).AverageResponseMS != nil {
		t.Fatal("missing samples must not imply zero latency")
	}
}
