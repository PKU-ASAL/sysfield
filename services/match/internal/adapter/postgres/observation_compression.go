package postgres

import (
	"context"
	"errors"
	"fmt"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"github.com/jackc/pgx/v5"
	"time"
)

var _ obs.CompressionStore = (*ObservationRetentionStore)(nil)

// RegisterCompression atomically registers an immutable sealed identity and its
// compress intent. Retrying discovery after a crash cannot lose the task.
func (s *ObservationRetentionStore) RegisterCompression(ctx context.Context, seg obs.Segment, localPresent bool) error {
	if err := validateCatalogSegment(seg); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO observation_maintenance_tasks(topology,sequence,operation) VALUES($1,$2,'compress') ON CONFLICT(topology,sequence,operation) DO NOTHING`, seg.Topology, int64(seg.Sequence))
	if err != nil {
		return err
	}
	var id int64
	if err = tx.QueryRow(ctx, `SELECT id FROM observation_maintenance_tasks WHERE topology=$1 AND sequence=$2 AND operation='compress' FOR UPDATE`, seg.Topology, int64(seg.Sequence)).Scan(&id); err != nil {
		return err
	}
	if err = registerCatalogSegment(ctx, tx, seg); err != nil {
		return err
	}
	if !localPresent {
		// Missing derived files can be regenerated without modifying source evidence.
		// Lock ordering matches CompleteCompression: task before catalog on updates.
		_, err = tx.Exec(ctx, `UPDATE observation_maintenance_tasks SET state='queued',lease_owner=NULL,lease_token=NULL,lease_until=NULL,next_attempt_at=now(),last_error='unavailable',updated_at=now() WHERE topology=$1 AND sequence=$2 AND operation='compress' AND state='complete'`, seg.Topology, int64(seg.Sequence))
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func (s *ObservationRetentionStore) CompleteCompression(ctx context.Context, task obs.MaintenanceTask, result obs.LocalRepresentation) error {
	if !validRetentionIdentity(result.Topology, result.Sequence) || result.PhysicalBytes <= 0 || result.File != fmt.Sprintf("events-%020d-%s.zst", result.Sequence, result.SHA256) || len(task.LeaseToken) != 48 {
		return obs.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var topology, operation, state, token string
	var sequence int64
	var deadline *time.Time
	err = tx.QueryRow(ctx, `SELECT topology,sequence,operation,state,COALESCE(lease_token,''),lease_until FROM observation_maintenance_tasks WHERE id=$1 FOR UPDATE`, task.ID).Scan(&topology, &sequence, &operation, &state, &token, &deadline)
	if errors.Is(err, pgx.ErrNoRows) {
		return obs.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	if token != task.LeaseToken || operation != "compress" || topology != result.Topology || uint64(sequence) != result.Sequence {
		return obs.ErrStaleClaim
	}
	var now time.Time
	if err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	if state != "complete" && (state != "leased" || deadline == nil || !deadline.After(now)) {
		return obs.ErrStaleClaim
	}
	var hash, published string
	if err = tx.QueryRow(ctx, `SELECT sha256,publication_state FROM observation_segment_catalog WHERE topology=$1 AND sequence=$2 FOR UPDATE`, topology, sequence).Scan(&hash, &published); err != nil {
		return err
	}
	if hash != result.SHA256 || (published != "sealed" && published != "compressed") {
		return obs.ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO observation_local_representations(topology,sequence,encoding,file_name,physical_bytes,logical_sha256) VALUES($1,$2,'zstd-frames-v1',$3,$4,$5) ON CONFLICT DO NOTHING`, topology, sequence, result.File, result.PhysicalBytes, result.SHA256)
	if err != nil {
		return err
	}
	var file string
	var size int64
	var storedHash string
	if err = tx.QueryRow(ctx, `SELECT file_name,physical_bytes,logical_sha256 FROM observation_local_representations WHERE topology=$1 AND sequence=$2 AND encoding='zstd-frames-v1'`, topology, sequence).Scan(&file, &size, &storedHash); err != nil {
		return err
	}
	if file != result.File || size != result.PhysicalBytes || storedHash != result.SHA256 {
		return obs.ErrConflict
	}
	if _, err = tx.Exec(ctx, `UPDATE observation_segment_catalog SET publication_state='compressed',updated_at=now() WHERE topology=$1 AND sequence=$2`, topology, sequence); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE observation_maintenance_tasks SET state='complete',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=now() WHERE id=$1 AND (state='complete' OR lease_until>clock_timestamp())`, task.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return obs.ErrStaleClaim
	}
	return tx.Commit(ctx)
}
