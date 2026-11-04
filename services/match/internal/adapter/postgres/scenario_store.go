package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/publish"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
func (s *ScenarioStore) SaveScenario(ctx context.Context, rev scenario.Revision, flags []campaign.FlagSpec) error {
	metadataJSON, err := marshalMetadata(rev.Metadata)
	if err != nil {
		return err
	}
	flagsJSON, err := marshalFlags(flags)
	if err != nil {
		return err
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO scenarios (revision_id, digest, bundle_ref, published_at, metadata, canary_variable)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)
		ON CONFLICT (revision_id) DO NOTHING
	`, rev.RevisionID, rev.Digest, rev.BundleRef, rev.PublishedAt, metadataJSON, flagsJSON)
	if err != nil {
		return fmt.Errorf("postgres: save scenario %s: %w", rev.RevisionID, err)
	}
	return nil
}

// GetScenario reads one revision and its flag list back, returning
// scenario.ErrNotFound when no such row exists — the core-level sentinel, so
// app-layer callers can recognise a missing scenario without importing this
// adapter.
func (s *ScenarioStore) GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error) {
	var (
		rev         scenario.Revision
		canaryRaw   string
		metadataRaw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT revision_id, digest, bundle_ref, published_at, metadata, canary_variable
		FROM scenarios
		WHERE revision_id = $1
	`, revisionID).Scan(
		&rev.RevisionID, &rev.Digest, &rev.BundleRef, &rev.PublishedAt, &metadataRaw, &canaryRaw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return scenario.Revision{}, nil, scenario.ErrNotFound
	}
	if err != nil {
		return scenario.Revision{}, nil, fmt.Errorf("postgres: get scenario %s: %w", revisionID, err)
	}
	rev.Metadata = decodeMetadata(metadataRaw)
	return rev, decodeFlags(canaryRaw), nil
}

// ListScenarios returns every published revision with its metadata. It backs
// the reverse-look-up a topology name's short form does — the short is a hash
// of the revision id, so resolving it means walking the (small) scenarios table
// and computing each revision's short in Go. There is no SQL path: short is not
// a column and pgcrypto is not a dependency.
func (s *ScenarioStore) ListScenarios(ctx context.Context) ([]scenario.Revision, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT revision_id, digest, bundle_ref, published_at, metadata
		FROM scenarios
		ORDER BY published_at
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list scenarios: %w", err)
	}
	defer rows.Close()

	var out []scenario.Revision
	for rows.Next() {
		var (
			rev         scenario.Revision
			metadataRaw []byte
		)
		if err := rows.Scan(&rev.RevisionID, &rev.Digest, &rev.BundleRef, &rev.PublishedAt, &metadataRaw); err != nil {
			return nil, fmt.Errorf("postgres: scan scenario: %w", err)
		}
		rev.Metadata = decodeMetadata(metadataRaw)
		out = append(out, rev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list scenarios: %w", err)
	}
	return out, nil
}

// DeleteScenarios atomically removes revisions that have never been attached
// to a campaign. Locking every requested scenario row keeps a concurrent
// campaign commit from acquiring the foreign-key key-share lock between the
// reference check and the delete.
func (s *ScenarioStore) DeleteScenarios(ctx context.Context, revisionIDs []string) error {
	ids := append([]string(nil), revisionIDs...)
	sort.Strings(ids)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin delete scenarios: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck -- commit below decides the outcome

	found, err := queryRevisionIDs(ctx, tx, `
		SELECT revision_id
		FROM scenarios
		WHERE revision_id = ANY($1)
		ORDER BY revision_id
		FOR UPDATE
	`, ids)
	if err != nil {
		return fmt.Errorf("postgres: lock scenarios for deletion: %w", err)
	}
	if len(found) != len(ids) {
		missing := missingRevisionIDs(ids, found)
		return fmt.Errorf("%w: %s", scenario.ErrNotFound, strings.Join(missing, ", "))
	}

	inUse, err := queryRevisionIDs(ctx, tx, `
		SELECT DISTINCT revision_id
		FROM campaign_scenarios
		WHERE revision_id = ANY($1)
		ORDER BY revision_id
	`, ids)
	if err != nil {
		return fmt.Errorf("postgres: check scenario references: %w", err)
	}
	if len(inUse) > 0 {
		return fmt.Errorf("%w: %s", scenario.ErrInUse, strings.Join(inUse, ", "))
	}

	if _, err := tx.Exec(ctx, `DELETE FROM scenarios WHERE revision_id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("postgres: delete scenarios: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit delete scenarios: %w", err)
	}
	return nil
}

type revisionIDQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func queryRevisionIDs(ctx context.Context, q revisionIDQuerier, sql string, ids []string) ([]string, error) {
	rows, err := q.Query(ctx, sql, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func missingRevisionIDs(requested, found []string) []string {
	known := make(map[string]struct{}, len(found))
	for _, id := range found {
		known[id] = struct{}{}
	}
	missing := make([]string, 0, len(requested)-len(found))
	for _, id := range requested {
		if _, ok := known[id]; !ok {
			missing = append(missing, id)
		}
	}
	return missing
}

// marshalFlags serializes a flag list into the JSON text stored in the
// canary_variable column (which is TEXT, not jsonb — its legacy role was a
// single variable name). A nil list serializes as "[]" so the column never
// holds NULL.
func marshalFlags(flags []campaign.FlagSpec) (string, error) {
	if flags == nil {
		flags = []campaign.FlagSpec{}
	}
	raw, err := json.Marshal(flags)
	if err != nil {
		return "", fmt.Errorf("postgres: marshal scenario flags: %w", err)
	}
	return string(raw), nil
}

// decodeFlags parses the canary_variable column back into a flag list. An
// empty column, or one that is not valid JSON (a legacy single-variable row),
// yields nil — a scenario with no declared flags.
func decodeFlags(raw string) []campaign.FlagSpec {
	if raw == "" {
		return nil
	}
	var flags []campaign.FlagSpec
	if err := json.Unmarshal([]byte(raw), &flags); err != nil {
		return nil
	}
	return flags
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
