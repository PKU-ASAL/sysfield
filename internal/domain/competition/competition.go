package competition

import (
	"errors"
	"fmt"
	"time"
)

type CompetitionState string

type CompetitionKind string

const (
	CompetitionKindCompetition CompetitionKind = "competition"
	CompetitionKindTrial       CompetitionKind = "trial"
)

const DefaultMetadataRetention = 90 * 24 * time.Hour

const (
	CompetitionDraft     CompetitionState = "draft"
	CompetitionFrozen    CompetitionState = "frozen"
	CompetitionPreparing CompetitionState = "preparing"
	CompetitionReady     CompetitionState = "ready"
	CompetitionRunning   CompetitionState = "running"
	CompetitionEnded     CompetitionState = "ended"
	CompetitionArchived  CompetitionState = "archived"
	CompetitionFailed    CompetitionState = "failed"
	CompetitionAborting  CompetitionState = "aborting"
	CompetitionAborted   CompetitionState = "aborted"
	CompetitionDiscarded CompetitionState = "discarded"
)

var (
	ErrInvalidCompetition      = errors.New("invalid competition")
	ErrInvalidCompetitionState = errors.New("invalid competition state")
	ErrCompetitionTransition   = errors.New("invalid competition transition")
	ErrCompetitionNotReady     = errors.New("competition is not ready")
	ErrCompetitionNotPreflight = errors.New("competition preflight has not passed")
	ErrCompetitionStillRunning = errors.New("competition is still running")
)

type Competition struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Kind        CompetitionKind  `json:"kind"`
	State       CompetitionState `json:"state"`
	Version     int64            `json:"version"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	FrozenAt    *time.Time       `json:"frozen_at,omitempty"`
	OpenedAt    *time.Time       `json:"opened_at,omitempty"`
	EndedAt     *time.Time       `json:"ended_at,omitempty"`
	RetainUntil *time.Time       `json:"retain_until,omitempty"`
}

func NewCompetition(id, name string, now time.Time) (Competition, error) {
	if id == "" || name == "" || now.IsZero() {
		return Competition{}, ErrInvalidCompetition
	}
	return Competition{ID: id, Name: name, Kind: CompetitionKindCompetition, State: CompetitionDraft, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (c Competition) Validate() error {
	if c.ID == "" || c.Name == "" || c.Version < 1 || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		return ErrInvalidCompetition
	}
	switch c.Kind {
	case CompetitionKindCompetition, CompetitionKindTrial:
	default:
		return ErrInvalidCompetition
	}
	switch c.State {
	case CompetitionDraft, CompetitionFrozen, CompetitionPreparing, CompetitionReady, CompetitionRunning, CompetitionEnded, CompetitionArchived, CompetitionFailed, CompetitionAborting, CompetitionAborted, CompetitionDiscarded:
	default:
		return ErrInvalidCompetitionState
	}
	return nil
}

func (c *Competition) Freeze(now time.Time) error {
	if c.State != CompetitionDraft || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionFrozen, now, func() { t := now.UTC(); c.FrozenAt = &t })
}

func (c *Competition) BeginPreparation(preflightPassed bool, now time.Time) error {
	if c.State != CompetitionFrozen || !preflightPassed || now.IsZero() {
		if c.State == CompetitionFrozen && !preflightPassed {
			return ErrCompetitionNotPreflight
		}
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionPreparing, now, nil)
}

func (c *Competition) MarkReady(readyItems, expectedItems int, now time.Time) error {
	if c.State != CompetitionPreparing || expectedItems < 1 || readyItems != expectedItems || now.IsZero() {
		return ErrCompetitionNotReady
	}
	return c.transition(CompetitionReady, now, nil)
}

func (c *Competition) Open(now time.Time) error {
	if c.State != CompetitionReady || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionRunning, now, func() { t := now.UTC(); c.OpenedAt = &t })
}

func (c *Competition) End(now time.Time) error {
	if c.State != CompetitionRunning || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionEnded, now, func() {
		endedAt := now.UTC()
		retainedUntil := endedAt.Add(DefaultMetadataRetention)
		c.EndedAt = &endedAt
		c.RetainUntil = &retainedUntil
	})
}

func (c *Competition) Archive(clean bool, now time.Time) error {
	if c.State != CompetitionEnded || !clean || now.IsZero() {
		if c.State == CompetitionEnded && !clean {
			return ErrCompetitionStillRunning
		}
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionArchived, now, nil)
}

func (c *Competition) Fail(now time.Time) error {
	if c.State != CompetitionPreparing || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionFailed, now, nil)
}

func (c *Competition) RetryPreparation(preflightPassed bool, now time.Time) error {
	if c.State != CompetitionFailed || !preflightPassed || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionPreparing, now, nil)
}

func (c *Competition) BeginAbort(now time.Time) error {
	if (c.State != CompetitionPreparing && c.State != CompetitionFailed) || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionAborting, now, nil)
}

func (c *Competition) CompleteAbort(now time.Time) error {
	if c.State != CompetitionAborting || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionAborted, now, nil)
}

func (c *Competition) Discard(now time.Time) error {
	if (c.State != CompetitionDraft && c.State != CompetitionFrozen) || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionDiscarded, now, nil)
}

func (c *Competition) transition(state CompetitionState, now time.Time, update func()) error {
	c.State = state
	c.Version++
	c.UpdatedAt = now.UTC()
	if update != nil {
		update()
	}
	return nil
}

func (c Competition) String() string { return fmt.Sprintf("%s/%s", c.ID, c.State) }
