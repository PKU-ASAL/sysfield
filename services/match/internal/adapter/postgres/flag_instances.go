package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"github.com/jackc/pgx/v5"
)

// rotateFlagInstances runs inside the generation CAS transaction, after the
// assignment lock. Failure rolls back the generation, instances and subnet.
func (s *AssignmentRepository) rotateFlagInstances(ctx context.Context, tx pgx.Tx, id string, generation int) error {
	var raw string
	if err := tx.QueryRow(ctx, `SELECT canary_variable FROM assignments WHERE id=$1`, id).Scan(&raw); err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	var flags []campaign.FlagSpec
	if err := json.Unmarshal([]byte(raw), &flags); err != nil {
		return fmt.Errorf("decode rotation flag specs: %w", err)
	}
	names := make([]string, 0, len(flags))
	for _, f := range flags {
		names = append(names, f.Name)
	}
	instances, fingerprint, err := canary.DeriveInstances(s.flagKey, id, generation, names)
	if err != nil {
		return err
	}
	for _, instance := range instances {
		if _, err := tx.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,$2,$3,$4,$5)`, id, generation, instance.ObjectiveKey, instance.DerivationVersion, instance.Digest); err != nil {
			return fmt.Errorf("persist generation flag instance: %w", err)
		}
	}
	_, err = tx.Exec(ctx, `UPDATE assignments SET inputs_digest=$2 WHERE id=$1`, id, fingerprint)
	return err
}
