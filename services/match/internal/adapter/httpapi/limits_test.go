package httpapi

import (
	"testing"
	"time"
)

func TestRequestBudgetResetsAndBoundsStorage(t *testing.T) {
	l := newRequestBudget()
	now := time.Now()
	for i := 0; i < 2; i++ {
		if !l.allow("actor", 2, now) {
			t.Fatal("early rejection")
		}
	}
	if l.allow("actor", 2, now) {
		t.Fatal("limit bypass")
	}
	if !l.allow("actor", 2, now.Add(time.Minute)) {
		t.Fatal("window did not reset")
	}
}

func TestTeamBudgetRefillsWithoutBoundaryBurst(t *testing.T) {
	budget := newRequestBudget()
	now := time.Now()
	for range 10 {
		if !budget.allow("submit:c:t", 60, now) {
			t.Fatal("unexpected rejection")
		}
	}
	if budget.allow("submit:c:t", 60, now) {
		t.Fatal("burst exceeded")
	}
	if !budget.allow("submit:c:t", 60, now.Add(time.Second)) {
		t.Fatal("did not refill")
	}
	if budget.allow("submit:c:t", 60, now.Add(time.Second)) {
		t.Fatal("refill exceeded")
	}
	if !budget.allow("submit:c:other", 60, now) {
		t.Fatal("other team blocked")
	}
}
