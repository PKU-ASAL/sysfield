// Package scoring contains the small, deterministic scoring kernel. Storage and
// HTTP adapters decide when an event is committed; this package only computes
// the award for a first solve.
//
// Status: this is the rule vocabulary, not a live code path. Production
// submission applies the fixed rule inline in the store (see ScoringStore.Submit)
// and commits the event through the scoring_events/score_awards tables, so
// nothing in the running system calls Rule.Award today. LockedDynamic exists
// because the scoring migration plan requires locked-at-first-solve decay
// scoring; no scenario or campaign field can select it yet, which is why the
// prior-solve count it needs is not computed anywhere. Wiring it — reading a
// decay policy from the scenario and calling the rule in Submit — is the
// follow-up, and no caller should assume either rule is applied until then.
package scoring

import "errors"

var ErrInvalidEvent = errors.New("scoring: invalid event")

type Event struct {
	CampaignID   string
	AssignmentID string
	TeamID       string
	ScoringKey   string
	Kind         string
	BaseScore    int
}

type Award struct {
	Score int
}

// Rule computes a score from the number of prior awards for this scoring key.
type Rule interface {
	Award(baseScore, priorSolves int) (Award, error)
}

type LockedDynamic struct {
	Minimum int
	Decay   int
}

func (r LockedDynamic) Award(baseScore, priorSolves int) (Award, error) {
	if baseScore < 0 || priorSolves < 0 || r.Minimum < 0 || r.Decay < 0 {
		return Award{}, ErrInvalidEvent
	}
	if priorSolves == 0 {
		return Award{Score: baseScore}, nil
	}
	score := baseScore - r.Decay*priorSolves
	if score < r.Minimum {
		score = r.Minimum
	}
	return Award{Score: score}, nil
}

type Fixed struct{}

func (Fixed) Award(baseScore, priorSolves int) (Award, error) {
	if baseScore < 0 || priorSolves < 0 {
		return Award{}, ErrInvalidEvent
	}
	return Award{Score: baseScore}, nil
}
