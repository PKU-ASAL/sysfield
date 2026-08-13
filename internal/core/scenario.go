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
	content    []byte
	CreatedAt  time.Time
}

type ScenarioRevisionSnapshot struct {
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
		content:    append([]byte(nil), content...),
		CreatedAt:  time.Now().UTC(),
	}, nil
}

func (r ScenarioRevision) Content() []byte {
	return append([]byte(nil), r.content...)
}

func RehydrateScenarioRevision(snapshot ScenarioRevisionSnapshot) (ScenarioRevision, error) {
	if snapshot.ID == "" || snapshot.ScenarioID == "" || snapshot.Provider == "" || snapshot.Source == "" || snapshot.Digest == "" || len(snapshot.Content) == 0 || snapshot.CreatedAt.IsZero() {
		return ScenarioRevision{}, ErrInvalidScenarioRevision
	}
	digestBytes := sha256.Sum256(snapshot.Content)
	digest := hex.EncodeToString(digestBytes[:])
	if snapshot.Digest != digest || snapshot.ID != snapshot.ScenarioID+"-"+digest[:12] {
		return ScenarioRevision{}, ErrInvalidScenarioRevision
	}
	return ScenarioRevision{
		ID: snapshot.ID, ScenarioID: snapshot.ScenarioID, Provider: snapshot.Provider,
		Source: snapshot.Source, Digest: snapshot.Digest,
		content: append([]byte(nil), snapshot.Content...), CreatedAt: snapshot.CreatedAt,
	}, nil
}
