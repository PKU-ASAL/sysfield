package observationarchive

import (
	"fmt"
	"testing"
)

// BenchmarkCaptureCommit includes file and directory fsync. Results describe
// this filesystem only; sensor routing, Docker and Loki are measured by E2E.
func BenchmarkCaptureCommit(b *testing.B) {
	for _, n := range []int{1, 16, 256} {
		b.Run(fmt.Sprintf("batch_%d", n), func(b *testing.B) {
			w := NewWriter(b.TempDir(), 64<<20, 1)
			w.SetTotalLimit(64 << 30)
			defer w.Close()
			lines := make([]string, n)
			for i := range lines {
				lines[i] = fmt.Sprintf(`{"time":"2026-10-07T00:00:00Z","process_exec":{"process":{"exec_id":"fixture-%d","binary":"/bin/true","arguments":"capture-benchmark"}}}`, i)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := w.AppendBatch("cf-benchmark", lines); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(n), "events/commit")
		})
	}
}
