package observationarchive

import (
	"context"
	"errors"
	"testing"
	"time"
)

type workerStore struct {
	task                  MaintenanceTask
	completeErr           error
	failures, completions int
}

func (s *workerStore) RegisterCompression(context.Context, Segment, bool) error { return nil }
func (s *workerStore) Claim(context.Context, string, int, string) (MaintenanceTask, error) {
	return s.task, nil
}
func (s *workerStore) CompleteCompression(context.Context, MaintenanceTask, LocalRepresentation) error {
	s.completions++
	return s.completeErr
}
func (s *workerStore) Fail(context.Context, int64, string, string) error { s.failures++; return nil }

type workerSource struct {
	calls int
	err   error
}

func (s *workerSource) Discover(context.Context, func(Segment, bool) error) error { return nil }
func (s *workerSource) Compress(ctx context.Context, t MaintenanceTask) (LocalRepresentation, error) {
	s.calls++
	if ctx.Err() != nil {
		return LocalRepresentation{}, ctx.Err()
	}
	return LocalRepresentation{Topology: t.Topology, Sequence: t.Sequence}, s.err
}
func TestWorkerReplaysPublishedResultAfterCommitFailure(t *testing.T) {
	store := &workerStore{task: MaintenanceTask{ID: 1, Topology: "cf-a", Sequence: 1, LeaseToken: "token", LeaseUntil: time.Now().Add(time.Minute)}, completeErr: errors.New("commit lost")}
	source := &workerSource{}
	w := Worker{Store: store, Source: source, Owner: "slot"}
	if err := w.Step(t.Context()); err == nil {
		t.Fatal("commit failure ignored")
	}
	if store.failures != 0 {
		t.Fatal("ambiguous commit requeued")
	}
	store.completeErr = nil
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if source.calls != 2 || store.completions != 2 {
		t.Fatal("retry missing")
	}
	store.task.LeaseUntil = time.Now().Add(-time.Second)
	if err := w.Step(t.Context()); err == nil {
		t.Fatal("expired lease executed")
	}
	if store.completions != 2 || store.failures != 1 {
		t.Fatal("expired work completed")
	}
}
