package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

// ScenarioStore is the scenario write/read half of the publish use case. It is
// deliberately separate from Store (the reconcile store) and Reader (the
// assignment read path): publishing an immutable revision is a different
// concern from converging assignments, and the read path that will one day
// show a scenario asks yet another set of questions.
type ScenarioStore struct {
	pool *pgxpool.Pool
}

// NewScenarioStore builds a ScenarioStore over an already-connected pool.
func NewScenarioStore(pool *pgxpool.Pool) *ScenarioStore {
	return &ScenarioStore{pool: pool}
}

// Compile-time assertion that ScenarioStore satisfies the publish port
// declared in internal/app/publish. A failure to compile is a build break,
// not a test failure someone could skip past.
var _ publish.ScenarioStore = (*ScenarioStore)(nil)

// SaveScenario inserts one immutable revision row. It is idempotent by design:
// ON CONFLICT (revision_id) DO NOTHING means a repeated publish of the same
// bundle — content-addressed to the same revision_id — is a no-op, not an
// error.
func (s *ScenarioStore) SaveScenario(ctx context.Context, rev scenario.Revision, canaryVariable string) error {
	metadataJSON, err := marshalMetadata(rev.Metadata)
	if err != nil {
		return err
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO scenarios (revision_id, digest, bundle_ref, published_at, metadata, canary_variable)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)
		ON CONFLICT (revision_id) DO NOTHING
	`, rev.RevisionID, rev.Digest, rev.BundleRef, rev.PublishedAt, metadataJSON, canaryVariable)
	if err != nil {
		return fmt.Errorf("postgres: save scenario %s: %w", rev.RevisionID, err)
	}
	return nil
}

// GetScenario reads one revision and its canary variable back, returning
// scenario.ErrNotFound when no such row exists — the core-level sentinel, so
// app-layer callers can recognise a missing scenario without importing this
// adapter.
func (s *ScenarioStore) GetScenario(ctx context.Context, revisionID string) (scenario.Revision, string, error) {
	var (
		rev            scenario.Revision
		canaryVariable string
		metadataRaw    []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT revision_id, digest, bundle_ref, published_at, metadata, canary_variable
		FROM scenarios
		WHERE revision_id = $1
	`, revisionID).Scan(
		&rev.RevisionID, &rev.Digest, &rev.BundleRef, &rev.PublishedAt, &metadataRaw, &canaryVariable,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return scenario.Revision{}, "", scenario.ErrNotFound
	}
	if err != nil {
		return scenario.Revision{}, "", fmt.Errorf("postgres: get scenario %s: %w", revisionID, err)
	}
	rev.Metadata = decodeMetadata(metadataRaw)
	return rev, canaryVariable, nil
}

// marshalMetadata turns a metadata map into JSON text. A nil map serializes as
// the JSON literal "null", which a NOT NULL jsonb column would reject, so nil
// is normalized to the empty object first — the same shape the column's
// DEFAULT '{}' would have produced had the insert omitted the column.
func marshalMetadata(metadata map[string]string) (string, error) {
	if metadata == nil {
		metadata = map[string]string{}
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return "", fmt.Errorf("postgres: marshal scenario metadata: %w", err)
	}
	return string(raw), nil
}

// decodeMetadata turns a jsonb metadata column's bytes back into a map,
// normalizing SQL NULL to an empty (non-nil) map. A metadata object this
// package wrote itself always unmarshals; the fallback only guards a
// hand-edited row.
func decodeMetadata(raw []byte) map[string]string {
	if raw == nil {
		return map[string]string{}
	}
	var metadata map[string]string
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return map[string]string{}
	}
	if metadata == nil {
		return map[string]string{}
	}
	return metadata
}
