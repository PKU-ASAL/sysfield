package competition

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

const MaxAbortReasonBytes = 512

var ErrInvalidAbortRequest = errors.New("invalid preparation abort request")

type PreparationAbortState string

const (
	PreparationAbortRunning PreparationAbortState = "aborting"
	PreparationAbortBlocked PreparationAbortState = "blocked"
	PreparationAbortDone    PreparationAbortState = "aborted"
)

type PreparationAbortOperation struct {
	ID            string                `json:"id"`
	CompetitionID string                `json:"competition_id"`
	PreparationID string                `json:"preparation_id"`
	State         PreparationAbortState `json:"state"`
	RequestDigest string                `json:"request_digest"`
	Reason        string                `json:"reason"`
	TargetCount   int                   `json:"target_count"`
	BlockedCount  int                   `json:"blocked_count"`
	Version       int64                 `json:"version"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	CompletedAt   *time.Time            `json:"completed_at,omitempty"`
}

type AbortPreparationResult struct {
	Competition Competition               `json:"competition"`
	Preparation Preparation               `json:"preparation"`
	Operation   PreparationAbortOperation `json:"operation"`
}

type PreparationAbortStatus struct {
	Operation PreparationAbortOperation  `json:"operation"`
	Targets   []PreparationCleanupTarget `json:"targets"`
}

type PreparationCleanupTargetState string

const (
	CleanupTargetPending  PreparationCleanupTargetState = "pending"
	CleanupTargetCleaning PreparationCleanupTargetState = "cleaning"
	CleanupTargetCleaned  PreparationCleanupTargetState = "cleaned"
	CleanupTargetBlocked  PreparationCleanupTargetState = "blocked"
)

type PreparationCleanupTarget struct {
	ID                string                        `json:"id"`
	AbortOperationID  string                        `json:"abort_operation_id"`
	PreparationID     string                        `json:"preparation_id"`
	PreparationItemID string                        `json:"preparation_item_id"`
	AttemptID         string                        `json:"attempt_id"`
	SandboxID         string                        `json:"sandbox_id"`
	SandboxGeneration int64                         `json:"sandbox_generation"`
	DestroyGeneration int64                         `json:"destroy_generation,omitempty"`
	RetryDestroy      bool                          `json:"retry_destroy,omitempty"`
	State             PreparationCleanupTargetState `json:"state"`
	BlockedClass      string                        `json:"blocked_class,omitempty"`
	BlockedMessage    string                        `json:"blocked_message,omitempty"`
	CreatedAt         time.Time                     `json:"created_at"`
	UpdatedAt         time.Time                     `json:"updated_at"`
	CompletedAt       *time.Time                    `json:"completed_at,omitempty"`
}

type RetryPreparationAbortCommand struct {
	CompetitionID              string
	PreparationID              string
	OperationID                string
	ExpectedCompetitionVersion int64
	ExpectedPreparationVersion int64
	ExpectedOperationVersion   int64
	IdempotencyKey             string
	RequestedAt                time.Time
}

func (c RetryPreparationAbortCommand) Validate() error {
	if c.CompetitionID == "" || c.PreparationID == "" || c.OperationID == "" || c.ExpectedCompetitionVersion < 1 ||
		c.ExpectedPreparationVersion < 1 || c.ExpectedOperationVersion < 1 || c.IdempotencyKey == "" || len(c.IdempotencyKey) > 256 || c.RequestedAt.IsZero() {
		return ErrInvalidAbortRequest
	}
	return nil
}

func (c RetryPreparationAbortCommand) RequestDigest() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		CompetitionID              string `json:"competition_id"`
		PreparationID              string `json:"preparation_id"`
		OperationID                string `json:"operation_id"`
		ExpectedCompetitionVersion int64  `json:"expected_competition_version"`
		ExpectedPreparationVersion int64  `json:"expected_preparation_version"`
		ExpectedOperationVersion   int64  `json:"expected_operation_version"`
	}{c.CompetitionID, c.PreparationID, c.OperationID, c.ExpectedCompetitionVersion, c.ExpectedPreparationVersion, c.ExpectedOperationVersion})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

type PreparationCleanupObservation struct {
	SandboxExists          bool
	SandboxProvedAbsent    bool
	SandboxState           sandbox.SandboxState
	SandboxGeneration      int64
	NetworkReleased        bool
	AccessTerminal         bool
	ProfilesDeleted        bool
	GeneratedValuesRetired bool
}

type AbortPreparationCommand struct {
	CompetitionID              string    `json:"competition_id"`
	PreparationID              string    `json:"preparation_id"`
	ExpectedCompetitionVersion int64     `json:"expected_competition_version"`
	ExpectedPreparationVersion int64     `json:"expected_preparation_version"`
	Reason                     string    `json:"reason"`
	IdempotencyKey             string    `json:"-"`
	RequestedAt                time.Time `json:"-"`
}

func (c AbortPreparationCommand) Validate() error {
	reason := strings.TrimSpace(c.Reason)
	if c.CompetitionID == "" || c.PreparationID == "" || c.ExpectedCompetitionVersion < 1 || c.ExpectedPreparationVersion < 1 ||
		c.IdempotencyKey == "" || len(c.IdempotencyKey) > 256 || reason == "" || len(reason) > MaxAbortReasonBytes || !utf8.ValidString(reason) || c.RequestedAt.IsZero() {
		return ErrInvalidAbortRequest
	}
	return nil
}

func (c AbortPreparationCommand) RequestDigest() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		CompetitionID              string `json:"competition_id"`
		PreparationID              string `json:"preparation_id"`
		ExpectedCompetitionVersion int64  `json:"expected_competition_version"`
		ExpectedPreparationVersion int64  `json:"expected_preparation_version"`
		Reason                     string `json:"reason"`
	}{c.CompetitionID, c.PreparationID, c.ExpectedCompetitionVersion, c.ExpectedPreparationVersion, strings.TrimSpace(c.Reason)})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}
