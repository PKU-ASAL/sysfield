package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

var ErrInvalidScenarioRevision = errors.New("invalid scenario revision")

type ScenarioRevision struct {
	ID         string
	ScenarioID string
	Provider   string
	Source     string
	Digest     string
	Content    []byte
	CreatedAt  time.Time
}

func NewScenarioRevision(scenarioID, provider, source string, content []byte) (ScenarioRevision, error) {
	if scenarioID == "" || provider == "" || source == "" || len(content) == 0 {
		return ScenarioRevision{}, ErrInvalidScenarioRevision
	}

	digestBytes := sha256.Sum256(content)
	digest := hex.EncodeToString(digestBytes[:])

	return ScenarioRevision{
		ID:         scenarioID + "-" + digest[:12],
		ScenarioID: scenarioID,
		Provider:   provider,
		Source:     source,
		Digest:     digest,
		Content:    append([]byte(nil), content...),
		CreatedAt:  time.Now().UTC(),
	}, nil
}
