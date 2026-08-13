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
	Bundle     *BundleDescriptor
}

type BundleDescriptor struct {
	Digest          string
	Ref             string
	Size            int64
	ManifestVersion int
}

type ScenarioRevisionSnapshot struct {
	ID         string
	ScenarioID string
	Provider   string
	Source     string
	Digest     string
	Content    []byte
	CreatedAt  time.Time
	Bundle     *BundleDescriptor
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

func NewScenarioRevisionWithBundle(scenarioID, provider, source string, content []byte, bundle BundleDescriptor) (ScenarioRevision, error) {
	revision, err := NewScenarioRevision(scenarioID, provider, source, content)
	if err != nil {
		return ScenarioRevision{}, err
	}
	if bundle.Digest == "" || bundle.Ref == "" || bundle.Size <= 0 || bundle.ManifestVersion <= 0 {
		return ScenarioRevision{}, ErrInvalidScenarioRevision
	}
	revision.Bundle = &bundle
	return revision, nil
}

func (r ScenarioRevision) Content() []byte {
	return append([]byte(nil), r.content...)
}

func (r ScenarioRevision) Snapshot() ScenarioRevisionSnapshot {
	var bundle *BundleDescriptor
	if r.Bundle != nil {
		copy := *r.Bundle
		bundle = &copy
	}
	return ScenarioRevisionSnapshot{ID: r.ID, ScenarioID: r.ScenarioID, Provider: r.Provider, Source: r.Source, Digest: r.Digest, Content: r.Content(), CreatedAt: r.CreatedAt, Bundle: bundle}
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
	var bundle *BundleDescriptor
	if snapshot.Bundle != nil {
		if snapshot.Bundle.Digest == "" || snapshot.Bundle.Ref == "" || snapshot.Bundle.Size <= 0 || snapshot.Bundle.ManifestVersion <= 0 {
			return ScenarioRevision{}, ErrInvalidScenarioRevision
		}
		copy := *snapshot.Bundle
		bundle = &copy
	}
	return ScenarioRevision{
		ID: snapshot.ID, ScenarioID: snapshot.ScenarioID, Provider: snapshot.Provider,
		Source: snapshot.Source, Digest: snapshot.Digest,
		content: append([]byte(nil), snapshot.Content...), CreatedAt: snapshot.CreatedAt, Bundle: bundle,
	}, nil
}
