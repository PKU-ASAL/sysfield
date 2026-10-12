package campaign

import (
	"errors"
	"slices"
)

// Mode determines a seat's capabilities; teams have no permanent red/blue role.
type Mode string

const (
	ModeOffensive   Mode = "offensive"
	ModeAdversarial Mode = "adversarial"
)

var (
	ErrInvalidMatch = errors.New("campaign: invalid match")
	ErrFrozenMode   = errors.New("campaign: committed mode is immutable")
)

func (m Mode) Valid() bool { return m == ModeOffensive || m == ModeAdversarial }

func ValidateModeChange(state State, current, next Mode) error {
	if !current.Valid() || !next.Valid() || !slices.Contains(AllStates(), state) {
		return ErrInvalidMatch
	}
	if state != StateDraft && current != next {
		return ErrFrozenMode
	}
	return nil
}
