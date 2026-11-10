package httpapi

import (
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestSubmissionAdmissionIsBoundedAndReleased(t *testing.T) {
	a := newSubmissionAdmission(4, 2)
	release, ok := a.acquire("a")
	if !ok {
		t.Fatal("first")
	}
	second, ok := a.acquire("a")
	if !ok {
		t.Fatal("second")
	}
	if _, ok = a.acquire("a"); ok {
		t.Fatal("team overflow")
	}
	release()
	release()
	second()
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if done, ok := a.acquire("x"); ok {
				time.Sleep(time.Millisecond)
				done()
			}
		}()
	}
	wg.Wait()
	if a.active != 0 || len(a.teams) != 0 {
		t.Fatal("leaked slots")
	}
}

type waitBody struct {
	entered chan struct{}
	release chan struct{}
}

func (b *waitBody) Read(_ []byte) (int, error) { close(b.entered); <-b.release; return 0, io.EOF }
func (b *waitBody) Close() error               { return nil }
func TestIncompleteBodyDoesNotOccupySubmissionSlots(t *testing.T) {
	body := &waitBody{entered: make(chan struct{}), release: make(chan struct{})}
	s := New(Dependencies{Scoring: absentProgress{}})
	r := httptest.NewRequest("POST", "/", nil)
	r.Body = body
	done := make(chan struct{})
	go func() { s.handleContestantSubmit(httptest.NewRecorder(), r); close(done) }()
	<-body.entered
	if s.admission.snapshot()["in_flight"] != 0 {
		t.Fatal("stalled body occupies processing slot")
	}
	close(body.release)
	<-done
}
