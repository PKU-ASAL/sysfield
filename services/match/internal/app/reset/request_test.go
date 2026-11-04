package reset

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"testing"
	"time"
)

type fairnessStore struct {
	RequestStore
	requests            []Request
	attempted, advanced []string
}

func (s *fairnessStore) DueRequests(context.Context) ([]Request, error) { return s.requests, nil }
func (s *fairnessStore) AttemptRequest(_ context.Context, id string) error {
	s.attempted = append(s.attempted, id)
	return nil
}
func (s *fairnessStore) AdvanceRequest(_ context.Context, id string, _ time.Time) error {
	s.advanced = append(s.advanced, id)
	return nil
}

type failingPeer struct{}

func (failingPeer) RevokeForReset(context.Context, string) error { return errors.New("peer offline") }
func TestFailedRevocationRotatesBeforeIOAndDoesNotBlockHealthyRequest(t *testing.T) {
	s := &fairnessStore{requests: []Request{{ID: "bad", AssignmentID: "a", Status: "running"}, {ID: "good", AssignmentID: "b", Status: "pending"}}}
	u := New(s, ClockFunc(time.Now), time.Minute).CoordinateWith(coordination.NewKeyed()).WithAccessRevocation(failingPeer{})
	if u.RecoverRequests(t.Context()) == nil {
		t.Fatal("expected error")
	}
	if len(s.attempted) != 2 || s.attempted[0] != "bad" || s.attempted[1] != "good" {
		t.Fatal(s.attempted)
	}
	if len(s.advanced) != 1 || s.advanced[0] != "good" {
		t.Fatal(s.advanced)
	}
}
