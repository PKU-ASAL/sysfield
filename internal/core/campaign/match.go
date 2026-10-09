package campaign

import (
	"errors"
	"fmt"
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
	ErrFrozenMatch  = errors.New("campaign: finalized pairing is immutable")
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

type SeatRole string

const (
	SeatRed  SeatRole = "red"
	SeatBlue SeatRole = "blue"
)

// MatchSeat references a campaign participation. Persistence must also enforce
// the campaign/team foreign key; this pure type cannot prove membership exists.
type MatchSeat struct {
	ID         string
	CampaignID string
	TeamID     string
	Role       SeatRole
}

// Match owns one shared assignment. Finalized freezes the pairing only: runtime
// readiness and lifecycle still belong to Campaign and Assignment.
type Match struct {
	ID           string
	CampaignID   string
	AssignmentID string
	Seats        []MatchSeat
	Finalized    bool
}

func (m Match) Validate(mode Mode) error {
	if !mode.Valid() || m.ID == "" || m.CampaignID == "" || m.AssignmentID == "" || len(m.Seats) < 1 || len(m.Seats) > 2 {
		return ErrInvalidMatch
	}
	roles := make(map[SeatRole]bool, len(m.Seats))
	teams := make(map[string]bool, len(m.Seats))
	ids := make(map[string]bool, len(m.Seats))
	for _, s := range m.Seats {
		if s.ID == "" || s.TeamID == "" || s.CampaignID != m.CampaignID || (s.Role != SeatRed && s.Role != SeatBlue) || roles[s.Role] || teams[s.TeamID] || ids[s.ID] {
			return ErrInvalidMatch
		}
		roles[s.Role], teams[s.TeamID], ids[s.ID] = true, true, true
	}
	if !roles[SeatRed] || (mode == ModeAdversarial && !roles[SeatBlue]) {
		return fmt.Errorf("%w: required seat missing", ErrInvalidMatch)
	}
	return nil
}
func (m *Match) Finalize(mode Mode) error {
	if err := m.Validate(mode); err != nil {
		return err
	}
	m.Finalized = true
	return nil
}

// CheckReplacement validates a proposed update within an unchanged mode.
// Draft mode changes must separately validate the old/new pairing under their
// respective modes and call ValidateModeChange in the same application use case.
// Callers must load the current row under the transaction's ownership locks.
func (m Match) CheckReplacement(next Match, mode Mode) error {
	if err := m.Validate(mode); err != nil {
		return err
	}
	if err := next.Validate(mode); err != nil {
		return err
	}
	if m.ID != next.ID || m.CampaignID != next.CampaignID {
		return ErrInvalidMatch
	}
	if !m.Finalized {
		return nil
	}
	if !next.Finalized || m.AssignmentID != next.AssignmentID || len(m.Seats) != len(next.Seats) {
		return ErrFrozenMatch
	}
	for _, seat := range m.Seats {
		if !slices.Contains(next.Seats, seat) {
			return ErrFrozenMatch
		}
	}
	return nil
}
