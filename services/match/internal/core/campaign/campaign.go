package campaign

import (
	"errors"
	"fmt"
	"time"
)

var ErrInvalidTransition = errors.New("invalid campaign transition")

// ErrNotFound reports that a campaign id resolves to no campaign. It lives in
// core so any app-layer use case can recognise a missing campaign without
// importing the storage adapter — the adapter maps its "no such row" onto this.
var ErrNotFound = errors.New("campaign not found")

// State deliberately has no "preparing" or "ready" member. Whether every
// assignment converged is a projection over the assignments table, not a field
// anyone writes. A writable readiness field is how the first shadow state
// machine grew in the previous system.
type State string

const (
	StateDraft     State = "draft"
	StateCommitted State = "committed"
	StateOpen      State = "open"
	StateClosed    State = "closed"
	StateArchived  State = "archived"
	StateDiscarded State = "discarded"
)

// allowedTransitions is the whole state machine. closed keeps instances alive
// for forensics; only archived destroys them, and neither can be undone.
var allowedTransitions = map[State][]State{
	StateDraft:     {StateCommitted, StateDiscarded},
	StateCommitted: {StateOpen, StateArchived, StateDiscarded},
	StateOpen:      {StateClosed, StateDiscarded},
	StateClosed:    {StateArchived, StateDiscarded},
	StateArchived:  nil,
	StateDiscarded: nil,
}

func AllStates() []State {
	return []State{StateDraft, StateCommitted, StateOpen, StateClosed, StateArchived, StateDiscarded}
}

func (s State) CanTransitionTo(next State) bool {
	for _, candidate := range allowedTransitions[s] {
		if candidate == next {
			return true
		}
	}
	return false
}

// ScoringPolicy is frozen campaign configuration; calculation belongs to scoring.
type ScoringPolicy struct {
	Mode           string `json:"mode"`
	MinimumPercent int    `json:"minimum_percent"`
	HalfLifeTeams  int    `json:"half_life_teams"`
}

type Campaign struct {
	ScoringPolicy ScoringPolicy
	ID            string
	Mode          Mode
	Name          string
	State         State
	Disclosure    string
	WindowOpenAt  time.Time
	WindowCloseAt time.Time
	// MaxTeams caps how many teams may be added; 0 means unlimited.
	MaxTeams int
	// MaxActivePerTeam caps how many assignments a team keeps active at once;
	// the rest are suspended. Default 1.
	MaxActivePerTeam     int
	ResetMax             int
	ResetCooldownSeconds int
	Version              int64
}

func (c *Campaign) TransitionTo(next State) error {
	if !c.State.CanTransitionTo(next) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, c.State, next)
	}
	c.State = next
	return nil
}

// AcceptsEnrollment reports whether new teams may join at the given time.
func (c Campaign) AcceptsEnrollment(now time.Time) bool {
	return (c.State == StateCommitted || c.State == StateOpen) && c.WindowCloseAt.After(now)
}
