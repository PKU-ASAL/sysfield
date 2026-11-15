// Package scoring contains the small, deterministic scoring kernel. Storage and
// HTTP adapters decide when an event is committed; this package only computes
// the award for a first solve.
//
// Policy is used by the PostgreSQL award transaction. LockedDynamic below is
// the legacy linear rule vocabulary; active dynamic campaigns use Policy's
// locked_exponential rule and immutable solve records.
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
