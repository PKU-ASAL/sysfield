package scoring

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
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
	if len(cursor.ID) != 36 || cursor.ID[8] != '-' || cursor.ID[13] != '-' || cursor.ID[18] != '-' || cursor.ID[23] != '-' {
		return nil, ErrInvalidCursor
	}
	if rawID, err := hex.DecodeString(strings.ReplaceAll(cursor.ID, "-", "")); err != nil || len(rawID) != 16 {
		return nil, ErrInvalidCursor
	}
	return &cursor, nil
}

func EncodeSubmissionCursor(cursor SubmissionCursor) string {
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
