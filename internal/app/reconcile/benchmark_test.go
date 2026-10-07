package reconcile_test

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"
)

// BenchmarkGlobalGateIsolation is synthetic: one real Loop, in-memory stores,
// eight concurrent gate-protected reads, and one externally delayed Destroy.
// The 2 ms timer models remote latency; it is not a timing assertion or a
// production latency estimate. At one team, requests target the slow team;
// at 10/50 teams they target another team. Fixture setup is outside ns/op.
func BenchmarkGlobalGateIsolation(b *testing.B) {
	const requests = 8
	const remoteDelay = 2 * time.Millisecond
	for _, teams := range []int{1, 10, 50} {
		b.Run(fmt.Sprintf("teams=%d", teams), func(b *testing.B) {
			var totalRound, totalExternal, totalWait time.Duration
			waits := make([]time.Duration, 0, b.N*requests)
			for range b.N {
				b.StopTimer()
				fixture := newIsolationBaseline(b, teams)
				ctx, cancel := context.WithTimeout(b.Context(), 5*time.Second)
				roundDone := make(chan struct {
					duration time.Duration
					err      error
				}, 1)
				requestDone := make(chan time.Duration, requests)
				b.StartTimer()
				go func() {
					start := time.Now()
					_, err := fixture.loop.RunRound(ctx)
					roundDone <- struct {
						duration time.Duration
						err      error
					}{time.Since(start), err}
				}()
				select {
				case <-fixture.runtime.started:
				case <-ctx.Done():
					b.Fatal(ctx.Err())
				}
				<-fixture.gate.attempts
				for range requests {
					go func() {
						start := time.Now()
						fixture.gate.Lock()
						wait := time.Since(start)
						_ = fixture.store.get(fixture.otherID)
						fixture.gate.Unlock()
						requestDone <- wait
					}()
				}
				for range requests {
					<-fixture.gate.attempts
				}
				// All eight contenders have attempted acquisition before releasing A.
				timer := time.NewTimer(remoteDelay)
				<-timer.C
				close(fixture.runtime.release)
				round := <-roundDone
				if round.err != nil {
					b.Fatal(round.err)
				}
				totalRound += round.duration
				totalExternal += <-fixture.runtime.elapsed
				for range requests {
					wait := <-requestDone
					waits = append(waits, wait)
					totalWait += wait
				}
				cancel()
			}
			b.StopTimer()
			sort.Slice(waits, func(i, j int) bool { return waits[i] < waits[j] })
			b.ReportMetric(float64(totalRound.Nanoseconds())/float64(b.N), "round-ns/op")
			b.ReportMetric(float64(totalExternal.Nanoseconds())/float64(b.N), "external-ns/op")
			b.ReportMetric(float64(totalWait.Nanoseconds())/float64(len(waits)), "wait-ns/request")
			b.ReportMetric(float64(waits[(len(waits)*95+99)/100-1].Nanoseconds()), "p95-wait-ns")
			b.ReportMetric(requests, "requests/op")
		})
	}
}
