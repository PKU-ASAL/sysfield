package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/infra/postgres/migrations"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type Store struct {
	pool          *pgxpool.Pool
	lockPool      *pgxpool.Pool
	networkConfig NetworkConfig
}

func (s *Store) Health(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("postgres store is not initialized")
	}
	return s.pool.Ping(ctx)
}

func (s *Store) WithProviderMutationLock(ctx context.Context, sandboxID string, fn func(context.Context) error) error {
	if s == nil || s.pool == nil || sandboxID == "" || fn == nil {
		return fmt.Errorf("invalid provider mutation lock request")
	}
	lockPool := s.lockPool
	var temporary *pgxpool.Pool
	if lockPool == nil {
		config := s.pool.Config().Copy()
		config.MinConns = 0
		var err error
		temporary, err = pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			return fmt.Errorf("open provider mutation lock pool: %w", err)
		}
		defer temporary.Close()
		lockPool = temporary
	}
	tx, err := lockPool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin provider mutation lock: %w", err)
	}
	defer tx.Rollback(context.Background())
	lockKey := "cyberfield:provider-mutation:" + sandboxID
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return fmt.Errorf("acquire provider mutation lock: %w", err)
	}
	return fn(ctx)
}

type Option func(*Store) error

type NetworkConfig struct {
	AddressSpace  netip.Prefix
	SubnetBits    int
	Cooldown      time.Duration
	ReservedCIDRs []netip.Prefix
}

var defaultNetworkConfig = NetworkConfig{
	AddressSpace:  netip.MustParsePrefix("10.0.0.0/8"),
	SubnetBits:    24,
	Cooldown:      10 * time.Minute,
	ReservedCIDRs: []netip.Prefix{netip.MustParsePrefix("10.250.0.0/24")},
}

func WithNetworkConfig(config NetworkConfig) Option {
	return func(store *Store) error {
		if err := validateNetworkConfig(config); err != nil {
			return err
		}
		store.networkConfig = config
		return nil
	}
}

func Open(ctx context.Context, dsn string, options ...Option) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	lockPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("open postgres provider lock pool: %w", err)
	}
	store := &Store{pool: pool, lockPool: lockPool, networkConfig: defaultNetworkConfig}
	for _, option := range options {
		if err := option(store); err != nil {
			lockPool.Close()
			pool.Close()
			return nil, fmt.Errorf("configure postgres store: %w", err)
		}
	}
	if err := store.migrate(ctx); err != nil {
		lockPool.Close()
		pool.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() {
	if s.lockPool != nil {
		s.lockPool.Close()
	}
	s.pool.Close()
}

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1128353362)`); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version bigint PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS checksum text`); err != nil {
		return fmt.Errorf("add migration checksum: %w", err)
	}
	for _, migration := range []struct {
		version  int64
		sql      string
		checksum string
	}{
		{1, migrations.Initial, "2eba4de626fa329963ad75c662e0879372995d81ccc5b744a68346235d889a26"},
		{2, migrations.AddCompetitionKind, "6a52cd4501d101aecc1514c289590500d6bb0f4a4dff323b539193d3623a2bef"},
	} {
		checksumBytes := sha256.Sum256([]byte(migration.sql))
		checksum := hex.EncodeToString(checksumBytes[:])
		if checksum != migration.checksum {
			return fmt.Errorf("embedded migration %d checksum mismatch", migration.version)
		}
		var storedChecksum *string
		err := tx.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = $1`, migration.version).Scan(&storedChecksum)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read migration version %d: %w", migration.version, err)
		}
		if err == nil {
			if storedChecksum == nil || *storedChecksum != checksum {
				return fmt.Errorf("migration %d checksum mismatch", migration.version)
			}
			continue
		}
		if _, err := tx.Exec(ctx, migration.sql); err != nil {
			return fmt.Errorf("apply migration %d: %w", migration.version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`, migration.version, checksum); err != nil {
			return fmt.Errorf("record migration %d: %w", migration.version, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

func (s *Store) ClaimJobIntents(ctx context.Context, limit int, lease time.Duration) ([]sandbox.JobIntent, error) {
	if limit < 1 || lease <= 0 {
		return nil, fmt.Errorf("invalid job intent claim")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim job intents: %w", err)
	}
	defer tx.Rollback(ctx)
	claimToken := randomID()
	rows, err := tx.Query(ctx, `SELECT job_key, job_type, payload FROM job_intents
		WHERE dispatched_at IS NULL AND failed_at IS NULL AND (claimed_until IS NULL OR claimed_until < now())
		ORDER BY created_at, job_key FOR UPDATE SKIP LOCKED LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("select job intents: %w", err)
	}
	var intents []sandbox.JobIntent
	for rows.Next() {
		var intent sandbox.JobIntent
		if err := rows.Scan(&intent.Key, &intent.Type, &intent.Payload); err != nil {
			rows.Close()
			return nil, err
		}
		intent.Payload = append([]byte(nil), intent.Payload...)
		intent.ClaimToken = claimToken
		intents = append(intents, intent)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, intent := range intents {
		if _, err := tx.Exec(ctx, `UPDATE job_intents SET claimed_until=now()+$1::interval, claim_token=$2 WHERE job_key=$3`, lease.String(), claimToken, intent.Key); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return intents, nil
}

func (s *Store) MarkJobIntentFailed(ctx context.Context, key, claimToken, failure string) error {
	if key == "" || claimToken == "" || failure == "" {
		return sandbox.ErrConflict
	}
	tag, err := s.pool.Exec(ctx, `UPDATE job_intents SET failed_at=now(), error=$3, claimed_until=NULL, claim_token=NULL
		WHERE job_key=$1 AND claim_token=$2 AND claimed_until >= now() AND dispatched_at IS NULL AND failed_at IS NULL`, key, claimToken, failure)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) MarkJobIntentDispatched(ctx context.Context, key, claimToken string) error {
	if key == "" || claimToken == "" {
		return sandbox.ErrConflict
	}
	tag, err := s.pool.Exec(ctx, `UPDATE job_intents SET dispatched_at=now(), claimed_until=NULL, claim_token=NULL
		WHERE job_key=$1 AND claim_token=$2 AND claimed_until >= now() AND dispatched_at IS NULL`, key, claimToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) ResetForTest(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE access_leases, network_leases, generated_value_instances, initializations, job_intents, domain_events, provider_operations, sandboxes, scenario_revisions CASCADE`)
	return err
}

func (s *Store) CountDomainEventsForTest(ctx context.Context, aggregateID string, eventType sandbox.EventType) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM domain_events WHERE aggregate_id=$1 AND event_type=$2`, aggregateID, eventType).Scan(&count)
	return count, err
}

func (s *Store) CountJobIntentsForTest(ctx context.Context) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM job_intents`).Scan(&count)
	return count, err
}

func mapError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return sandbox.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return sandbox.ErrAlreadyExists
	}
	return err
}
