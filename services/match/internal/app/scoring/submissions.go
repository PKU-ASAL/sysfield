package scoring

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

const SubmissionPageSize = 20

var ErrInvalidCursor = errors.New("invalid submission cursor")

type Submission struct {
	ID          string    `json:"id"`
	SubmittedAt time.Time `json:"submitted_at"`
	Generation  *int      `json:"generation,omitempty"`
	Checkpoint  *int      `json:"checkpoint,omitempty"`
	Status      string    `json:"status"`
	ScoreDelta  int       `json:"score_delta"`
}

type Submissions struct {
	Items         []Submission `json:"items"`
	NextCursor    string       `json:"next_cursor,omitempty"`
	CompleteSince time.Time    `json:"complete_since"`
}

type AdminSubmission struct {
	ID               string    `json:"id"`
	SubmittedAt      time.Time `json:"submitted_at"`
	TeamID           string    `json:"team_id"`
	TeamName         string    `json:"team_name"`
	AssignmentID     string    `json:"assignment_id"`
	ScenarioName     string    `json:"scenario_name"`
	ScenarioRevision string    `json:"scenario_revision_id"`
	Generation       *int      `json:"generation,omitempty"`
	Checkpoint       *int      `json:"checkpoint,omitempty"`
	Status           string    `json:"status"`
	ScoreDelta       int       `json:"score_delta"`
}

type AdminSubmissions struct {
	Items         []AdminSubmission `json:"items"`
	NextCursor    string            `json:"next_cursor,omitempty"`
	CompleteSince time.Time         `json:"complete_since"`
}

type AdminSubmissionCursor struct {
	CampaignID  string    `json:"campaign"`
	SubmittedAt time.Time `json:"time"`
	ID          int64     `json:"id"`
}

// The Assignment is part of the position, never a caller-selected query scope.
type SubmissionCursor struct {
	AssignmentID string    `json:"assignment"`
	SubmittedAt  time.Time `json:"time"`
	ID           string    `json:"id"`
}

func DecodeSubmissionCursor(value, assignmentID string) (*SubmissionCursor, error) {
	if value == "" {
		return nil, nil
	}
	if len(value) > 1024 {
		return nil, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var cursor SubmissionCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.AssignmentID != assignmentID || cursor.SubmittedAt.IsZero() || cursor.ID == "" {
		return nil, ErrInvalidCursor
	}
	return &cursor, nil
}

func EncodeSubmissionCursor(cursor SubmissionCursor) string {
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func DecodeAdminSubmissionCursor(value, campaignID string) (*AdminSubmissionCursor, error) {
	if value == "" {
		return nil, nil
	}
	if len(value) > 1024 {
		return nil, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var cursor AdminSubmissionCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.CampaignID != campaignID || cursor.SubmittedAt.IsZero() || cursor.ID <= 0 {
		return nil, ErrInvalidCursor
	}
	return &cursor, nil
}

func EncodeAdminSubmissionCursor(cursor AdminSubmissionCursor) string {
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (s *Service) Submissions(ctx context.Context, p identity.Principal, id, cursor string) (Submissions, error) {
	if p.SubjectID == "" {
		return Submissions{}, identity.ErrUnauthenticated
	}
	position, err := DecodeSubmissionCursor(cursor, id)
	if err != nil {
		return Submissions{}, err
	}
	return s.store.Submissions(ctx, p, id, position)
}

func (s *Service) AdminSubmissions(ctx context.Context, p identity.Principal, campaignID, cursor string) (AdminSubmissions, error) {
	if p.SubjectID == "" {
		return AdminSubmissions{}, identity.ErrUnauthenticated
	}
	if !p.IsAdmin() {
		return AdminSubmissions{}, identity.ErrForbidden
	}
	position, err := DecodeAdminSubmissionCursor(cursor, campaignID)
	if err != nil {
		return AdminSubmissions{}, err
	}
	return s.store.AdminSubmissions(ctx, p, campaignID, position)
}
