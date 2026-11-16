package observationexport

import (
	"context"
	"errors"
	"io"
	"testing"
)

type fakeSource struct {
	holds map[string]bool
	err   error
	opens int
}

type emptyStream struct{ snapshot Snapshot }

func (s emptyStream) Snapshot() Snapshot                 { return s.snapshot }
func (emptyStream) Next(context.Context) (Record, error) { return Record{}, io.EOF }
func (emptyStream) Close() error                         { return nil }

func (f *fakeSource) Open(_ context.Context, topology string, _ *Snapshot, _ Position) (Stream, error) {
	f.opens++
	if f.err != nil {
		return nil, f.err
	}
	if !f.holds[topology] {
		return nil, ErrNotCaptured
	}
	return emptyStream{Snapshot{PrefixDigest: topology}}, nil
}

func holding(topologies ...string) *fakeSource {
	f := &fakeSource{holds: map[string]bool{}}
	for _, t := range topologies {
		f.holds[t] = true
	}
	return f
}

func open(t *testing.T, f *Federated, topology string) (Stream, error) {
	t.Helper()
	return f.Open(context.Background(), topology, nil, Position{})
}

func TestArchiveIsReadFromTheHostThatHoldsIt(t *testing.T) {
	local, a, b := holding(), holding("cf-one-g0"), holding("cf-two-g0")
	f := NewFederated(Source{"local", local}, Source{"worker-a", a}, Source{"worker-b", b})
	for _, topology := range []string{"cf-one-g0", "cf-two-g0"} {
		stream, err := open(t, f, topology)
		if err != nil || stream.Snapshot().PrefixDigest != topology {
			t.Fatalf("%s: %v", topology, err)
		}
	}
}

func TestLaterChunksGoStraightToTheKnownHost(t *testing.T) {
	a, b := holding(), holding("cf-two-g0")
	f := NewFederated(Source{"worker-a", a}, Source{"worker-b", b})
	for i := 0; i < 3; i++ {
		if _, err := open(t, f, "cf-two-g0"); err != nil {
			t.Fatal(err)
		}
	}
	if a.opens != 1 || b.opens != 3 {
		t.Fatalf("worker-a asked %d times, worker-b %d", a.opens, b.opens)
	}
}

func TestArchiveNobodyHoldsIsNotCaptured(t *testing.T) {
	f := NewFederated(Source{"worker-a", holding()}, Source{"worker-b", holding()})
	if _, err := open(t, f, "cf-none-g0"); !errors.Is(err, ErrNotCaptured) {
		t.Fatalf("got %v", err)
	}
}

// An unreachable host may be the one holding the archive: answering "not
// captured" would turn missing evidence into a definite absence.
func TestUnreachableHostIsNotMistakenForAbsence(t *testing.T) {
	down := &fakeSource{err: errors.New("worker unreachable")}
	f := NewFederated(Source{"worker-a", holding()}, Source{"worker-b", down})
	_, err := open(t, f, "cf-two-g0")
	if err == nil || errors.Is(err, ErrNotCaptured) || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestReachableHolderAnswersEvenWhenAnotherHostIsDown(t *testing.T) {
	down := &fakeSource{err: errors.New("worker unreachable")}
	f := NewFederated(Source{"worker-a", down}, Source{"worker-b", holding("cf-two-g0")})
	if _, err := open(t, f, "cf-two-g0"); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotErrorsFromTheHolderAreNotRetriedElsewhere(t *testing.T) {
	changed := &fakeSource{err: ErrChanged}
	other := holding("cf-two-g0")
	f := NewFederated(Source{"worker-a", changed}, Source{"worker-b", other})
	if _, err := open(t, f, "cf-two-g0"); !errors.Is(err, ErrChanged) || other.opens != 0 {
		t.Fatalf("err=%v other asked %d times", err, other.opens)
	}
}

func TestKnownHostIsForgottenWhenItNoLongerHoldsTheArchive(t *testing.T) {
	a, b := holding("cf-two-g0"), holding()
	f := NewFederated(Source{"worker-a", a}, Source{"worker-b", b})
	if _, err := open(t, f, "cf-two-g0"); err != nil {
		t.Fatal(err)
	}
	delete(a.holds, "cf-two-g0")
	b.holds["cf-two-g0"] = true
	if _, err := open(t, f, "cf-two-g0"); err != nil {
		t.Fatalf("did not look again: %v", err)
	}
}

func TestSingleSourceBehavesLikeThatSource(t *testing.T) {
	f := NewFederated(Source{"local", holding("cf-one-g0")})
	if _, err := open(t, f, "cf-one-g0"); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, f, "cf-other-g0"); !errors.Is(err, ErrNotCaptured) {
		t.Fatalf("got %v", err)
	}
}
