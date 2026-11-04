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
