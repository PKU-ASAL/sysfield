package reset_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
)

type resetRevoker struct {
	store *fakeStore
	calls int
	err   error
}

func (r *resetRevoker) RevokeForReset(context.Context, string) error {
	r.calls++
	if r.store.assignment.Generation != 0 {
		return errors.New("generation advanced before revocation")
	}
	return r.err
}

func TestResetRevokesBeforeAdvancing(t *testing.T) {
	for _, fail := range []bool{false, true} {
		store := &fakeStore{assignment: campaign.Assignment{ID: "assignment", Generation: 0}, allow: true}
		r := &resetRevoker{store: store}
		if fail {
			r.err = errors.New("peer still live")
		}
		u := reset.New(store, store, reset.ClockFunc(time.Now), time.Minute).CoordinateWith(coordination.NewKeyed(), reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return false, nil })).WithAccessRevocation(r)
		next, err := u.Reset(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assignment")
		if r.calls != 1 {
			t.Fatal("missing revocation")
		}
		if fail {
			if err == nil || store.assignment.Generation != 0 {
				t.Fatal("failed revocation advanced generation")
			}
		} else if err != nil || next != 1 {
			t.Fatal(next, err)
		}
	}
}

func TestUnauthorizedResetDoesNotRevokeAccess(t *testing.T) {
	store := &fakeStore{assignment: campaign.Assignment{ID: "assignment"}, allow: true}
	r := &resetRevoker{store: store}
	u := reset.New(store, store, reset.ClockFunc(time.Now), time.Minute).CoordinateWith(coordination.NewKeyed(), reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return false, nil })).WithAccessRevocation(r)
	if _, err := u.Reset(t.Context(), identity.Principal{}, "assignment"); err == nil {
		t.Fatal("unauthenticated reset accepted")
	}
	if _, err := u.Reset(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "ordinary", Role: "user"}, "assignment"); err == nil {
		t.Fatal("unauthorized reset accepted")
	}
	if r.calls != 0 {
		t.Fatal("unauthorized request revoked a peer")
	}
}
