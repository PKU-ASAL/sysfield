package competition

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"
)

type PreparationState string

const (
	PreparationPending  PreparationState = "pending"
	PreparationRunning  PreparationState = "running"
	PreparationReady    PreparationState = "ready"
	PreparationFailed   PreparationState = "failed"
	PreparationEnded    PreparationState = "ended"
	PreparationAborting PreparationState = "aborting"
	PreparationAborted  PreparationState = "aborted"
)

type PreparationStage string

const (
	StagePending      PreparationStage = "pending"
	StageProvisioning PreparationStage = "provisioning"
	StageInitializing PreparationStage = "initializing"
	StageVerifying    PreparationStage = "verifying"
	StageReady        PreparationStage = "ready"
	StageFailed       PreparationStage = "failed"
	StageReplacing    PreparationStage = "replacing"
	StageDestroyed    PreparationStage = "destroyed"
)

var (
	ErrInvalidPreparation     = errors.New("invalid preparation")
	ErrInvalidPreparationItem = errors.New("invalid preparation item")
)

type Preparation struct {
	ID            string           `json:"id"`
	CompetitionID string           `json:"competition_id"`
	FrozenVersion int64            `json:"frozen_version"`
	State         PreparationState `json:"state"`
	Version       int64            `json:"version"`
	PreflightID   string           `json:"preflight_id"`
	ExpectedItems int              `json:"expected_items"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type PreparationItem struct {
	ID                string           `json:"id"`
	PreparationID     string           `json:"preparation_id"`
	TeamID            string           `json:"team_id"`
	ChallengeID       string           `json:"challenge_id"`
	SandboxID         string           `json:"sandbox_id"`
	SandboxGeneration int64            `json:"sandbox_generation"`
	Stage             PreparationStage `json:"stage"`
	FailureClass      string           `json:"failure_class,omitempty"`
	FailureMessage    string           `json:"failure_message,omitempty"`
	Attempt           int              `json:"attempt"`
	Version           int64            `json:"version"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

type PreparationView struct {
	Preparation Preparation       `json:"preparation"`
	Items       []PreparationItem `json:"items"`
}

func NewPreparation(id, competitionID string, frozenVersion int64, expectedItems int, preflightID string, now time.Time) (Preparation, error) {
	if id == "" || competitionID == "" || frozenVersion < 1 || expectedItems < 1 || preflightID == "" || now.IsZero() {
		return Preparation{}, ErrInvalidPreparation
	}
	now = now.UTC()
	return Preparation{ID: id, CompetitionID: competitionID, FrozenVersion: frozenVersion, State: PreparationPending, Version: 1, ExpectedItems: expectedItems, PreflightID: preflightID, CreatedAt: now, UpdatedAt: now}, nil
}

func NewPreparationItem(preparationID, competitionID string, frozenVersion int64, teamID, challengeID, sandboxID string, generation int64, now time.Time) (PreparationItem, error) {
	if preparationID == "" || competitionID == "" || frozenVersion < 1 || teamID == "" || challengeID == "" || sandboxID == "" || generation < 1 || now.IsZero() {
		return PreparationItem{}, ErrInvalidPreparationItem
	}
	now = now.UTC()
	return PreparationItem{ID: PreparationItemID(competitionID, frozenVersion, teamID, challengeID), PreparationID: preparationID, TeamID: teamID, ChallengeID: challengeID, SandboxID: sandboxID, SandboxGeneration: generation, Stage: StagePending, Version: 1, CreatedAt: now, UpdatedAt: now}, nil
}

func PreparationItemID(competitionID string, frozenVersion int64, teamID, challengeID string) string {
	return fmt.Sprintf("%s-v%d:%s:%s", competitionID, frozenVersion, teamID, challengeID)
}

// PreparationAttemptSandboxID returns the provider-safe identity owned by one
// immutable preparation item attempt. The readable attempt suffix guarantees
// replacement attempts cannot reuse the previous Sandbox identity, while the
// digest scopes the identity to the Preparation and matrix item.
func PreparationAttemptSandboxID(preparationID, itemID string, attempt int) (string, error) {
	if preparationID == "" || itemID == "" || attempt < 1 {
		return "", ErrInvalidPreparationItem
	}
	digest := sha256.Sum256([]byte(preparationID + "\x00" + itemID))
	return "cfp-" + hex.EncodeToString(digest[:16]) + "-a" + strconv.Itoa(attempt), nil
}

func SortItems(items []PreparationItem) {
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
}

func (p *Preparation) Start(now time.Time) error {
	if p.State != PreparationPending || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationRunning
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *Preparation) MarkReady(ready, expected int, now time.Time) error {
	if p.State != PreparationRunning || expected != p.ExpectedItems || ready != expected || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationReady
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *Preparation) MarkFailed(now time.Time) error {
	if p.State != PreparationRunning || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationFailed
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *Preparation) Retry(now time.Time) error {
	if p.State != PreparationFailed || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationRunning
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *Preparation) BeginAbort(now time.Time) error {
	if (p.State != PreparationPending && p.State != PreparationRunning && p.State != PreparationFailed) || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationAborting
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *Preparation) CompleteAbort(now time.Time) error {
	if p.State != PreparationAborting || now.IsZero() {
		return ErrInvalidPreparation
	}
	p.State = PreparationAborted
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}
