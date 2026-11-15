package enrollment

import (
	"context"
	"testing"
)

type batchStore struct {
	called bool
	drafts []InvitationDraft
}

func (s *batchStore) ReissueInvitations(_ context.Context, _ string, _ string, d []InvitationDraft) (BatchInvitations, error) {
	s.called = true
	s.drafts = d
	return BatchInvitations{Issued: []IssuedInvitation{{TeamID: d[0].TeamID}}, Skipped: []SkippedInvitation{}}, nil
}
func TestBatchInvitationValidationAndDigestBoundary(t *testing.T) {
	for _, ids := range [][]string{nil, {"a", "a"}, {""}, make([]string, 501)} {
		s := &batchStore{}
		_, err := IssueBatch(context.Background(), s, "c", "admin", ids)
		if err == nil || s.called {
			t.Fatal("invalid request reached store")
		}
	}
	s := &batchStore{}
	r, err := IssueBatch(context.Background(), s, "c", "admin", []string{"b", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if s.drafts[0].TeamID != "a" || len(r.Issued) != 1 || len(r.Issued[0].Invitation) != 50 || Digest(r.Issued[0].Invitation) != s.drafts[0].Digest {
		t.Fatal("wrong token/digest mapping")
	}
}
