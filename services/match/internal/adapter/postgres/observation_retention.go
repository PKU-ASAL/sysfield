package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ObservationRetentionStore coordinates maintenance only; it never writes the
// sensor archive or treats a completed task as proof of remote durability.
type ObservationRetentionStore struct{ pool *pgxpool.Pool }

func NewObservationRetentionStore(pool *pgxpool.Pool) *ObservationRetentionStore {
	return &ObservationRetentionStore{pool: pool}
}

var _ obs.Store = (*ObservationRetentionStore)(nil)

func validRetentionIdentity(topology string, sequence uint64) bool {
	return topology != "" && topology != "." && topology != ".." && len(topology) <= 255 && !strings.ContainsAny(topology, "/\\\x00") && sequence > 0 && sequence <= math.MaxInt64
}
func validOperation(operation string) bool {
	switch operation {
	case "seal", "compress", "upload", "verify", "reclaim":
		return true
	}
	return false
}

// UpsertSegment registers only sealed immutable evidence. State transitions for
// representations/reclamation require future verified operation-specific ports.
func validateCatalogSegment(seg obs.Segment) error {
	digest, err := hex.DecodeString(seg.SHA256)
	if !validRetentionIdentity(seg.Topology, seg.Sequence) || seg.State != obs.StateSealed || seg.SourceFile != fmt.Sprintf("events-%020d.jsonl", seg.Sequence) || seg.LogicalBytes < 0 || seg.EventCount < 0 || err != nil || len(digest) != 32 || strings.ToLower(seg.SHA256) != seg.SHA256 {
		return obs.ErrInvalid
	}
	return nil
}
func registerCatalogSegment(ctx context.Context, tx pgx.Tx, seg obs.Segment) error {
	_, err := tx.Exec(ctx, `INSERT INTO observation_segment_catalog(topology,sequence,source_file,logical_bytes,event_count,sha256,publication_state) VALUES($1,$2,$3,$4,$5,$6,'sealed') ON CONFLICT(topology,sequence) DO NOTHING`, seg.Topology, int64(seg.Sequence), seg.SourceFile, seg.LogicalBytes, seg.EventCount, seg.SHA256)
	if err != nil {
		return err
	}
	var file, hash string
	var bytes, events int64
	err = tx.QueryRow(ctx, `SELECT source_file,logical_bytes,event_count,sha256 FROM observation_segment_catalog WHERE topology=$1 AND sequence=$2 FOR SHARE`, seg.Topology, int64(seg.Sequence)).Scan(&file, &bytes, &events, &hash)
	if err != nil {
		return err
	}
	if file != seg.SourceFile || bytes != seg.LogicalBytes || events != seg.EventCount || hash != seg.SHA256 {
		return obs.ErrConflict
	}
	return nil
}
func (s *ObservationRetentionStore) UpsertSegment(ctx context.Context, seg obs.Segment) error {
	if err := validateCatalogSegment(seg); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = registerCatalogSegment(ctx, tx, seg); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *ObservationRetentionStore) Enqueue(ctx context.Context, topology string, sequence uint64, operation string) error {
	if !validRetentionIdentity(topology, sequence) || !validOperation(operation) {
		return obs.ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO observation_maintenance_tasks(topology,sequence,operation) VALUES($1,$2,$3) ON CONFLICT(topology,sequence,operation) DO NOTHING`, topology, int64(sequence), operation)
	return err
}

// An owner identifies one worker slot. Retrying Claim for a live slot returns
// its original token and deadline; expiration issues a fresh fencing token.
func (s *ObservationRetentionStore) Claim(ctx context.Context, owner string, leaseSeconds int, operation string) (obs.MaintenanceTask, error) {
	var task obs.MaintenanceTask
	if owner == "" || len(owner) > 128 || leaseSeconds < 1 || leaseSeconds > 3600 || !validOperation(operation) {
		return task, obs.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return task, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,23001))`, owner); err != nil {
		return task, err
	}
	var sequence int64
	err = tx.QueryRow(ctx, `SELECT id,topology,sequence,operation,attempts,lease_owner,lease_token,lease_until FROM observation_maintenance_tasks WHERE state='leased' AND lease_owner=$1 AND lease_until>clock_timestamp() ORDER BY id LIMIT 1 FOR UPDATE`, owner).Scan(&task.ID, &task.Topology, &sequence, &task.Operation, &task.Attempts, &task.LeaseOwner, &task.LeaseToken, &task.LeaseUntil)
	if err == nil {
		if task.Operation != operation {
			return obs.MaintenanceTask{}, obs.ErrConflict
		}
		task.Sequence = uint64(sequence)
		return task, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return task, err
	}
	err = tx.QueryRow(ctx, `SELECT id,topology,sequence,operation,attempts FROM observation_maintenance_tasks WHERE operation=$1 AND next_attempt_at<=clock_timestamp() AND (state='queued' OR (state='leased' AND lease_until<=clock_timestamp())) ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`, operation).Scan(&task.ID, &task.Topology, &sequence, &task.Operation, &task.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return task, obs.ErrNoTask
	}
	if err != nil {
		return task, err
	}
	token := make([]byte, 24)
	if _, err = rand.Read(token); err != nil {
		return task, err
	}
	task.Sequence = uint64(sequence)
	task.Attempts++
	task.LeaseOwner = owner
	task.LeaseToken = hex.EncodeToString(token)
	err = tx.QueryRow(ctx, `UPDATE observation_maintenance_tasks SET state='leased',attempts=$2,lease_owner=$3,lease_token=$4,lease_until=clock_timestamp()+make_interval(secs=>$5),updated_at=clock_timestamp() WHERE id=$1 RETURNING lease_until`, task.ID, task.Attempts, owner, task.LeaseToken, leaseSeconds).Scan(&task.LeaseUntil)
	if err != nil {
		return obs.MaintenanceTask{}, err
	}
	return task, tx.Commit(ctx)
}
func (s *ObservationRetentionStore) Complete(ctx context.Context, id int64, token string) error {
	return s.finish(ctx, id, token, "")
}
func (s *ObservationRetentionStore) Fail(ctx context.Context, id int64, token, reason string) error {
	// Accept bounded reason codes, never arbitrary external errors containing
	// payloads, credentials or filesystem paths.
	switch reason {
	case "io_error", "verification_failed", "unavailable", "interrupted":
	default:
		return obs.ErrInvalid
	}
	return s.finish(ctx, id, token, reason)
}
func (s *ObservationRetentionStore) finish(ctx context.Context, id int64, token, reason string) error {
	if id <= 0 || len(token) != 48 {
		return obs.ErrStaleClaim
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state, stored string
	var deadline *time.Time
	var serverNow time.Time
	var lastError *string
	err = tx.QueryRow(ctx, `SELECT state,COALESCE(lease_token,''),lease_until,clock_timestamp(),last_error FROM observation_maintenance_tasks WHERE id=$1 FOR UPDATE`, id).Scan(&state, &stored, &deadline, &serverNow, &lastError)
	if errors.Is(err, pgx.ErrNoRows) {
		return obs.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	if stored != token {
		return obs.ErrStaleClaim
	}
	if state == "complete" && reason == "" {
		return tx.Commit(ctx)
	}
	if state == "queued" && reason != "" && lastError != nil && *lastError == reason {
		return tx.Commit(ctx)
	}
	if state != "leased" || deadline == nil || !deadline.After(serverNow) {
		return obs.ErrStaleClaim
	}
	if reason == "" {
		_, err = tx.Exec(ctx, `UPDATE observation_maintenance_tasks SET state='complete',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=clock_timestamp() WHERE id=$1`, id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE observation_maintenance_tasks SET state='queued',lease_owner=NULL,lease_until=NULL,last_error=$2,next_attempt_at=clock_timestamp()+interval '1 minute',updated_at=clock_timestamp() WHERE id=$1`, id, reason)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *ObservationRetentionStore) ListSegments(ctx context.Context, topology string) ([]obs.Segment, error) {
	if !validRetentionIdentity(topology, 1) {
		return nil, obs.ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT topology,sequence,source_file,logical_bytes,event_count,sha256,publication_state FROM observation_segment_catalog WHERE topology=$1 ORDER BY sequence`, topology)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obs.Segment{}
	for rows.Next() {
		var x obs.Segment
		var seq int64
		if err := rows.Scan(&x.Topology, &seq, &x.SourceFile, &x.LogicalBytes, &x.EventCount, &x.SHA256, &x.State); err != nil {
			return nil, err
		}
		x.Sequence = uint64(seq)
		out = append(out, x)
	}
	return out, rows.Err()
}
