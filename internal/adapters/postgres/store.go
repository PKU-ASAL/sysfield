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
	"github.com/pku-asal/cyberfield/internal/adapters/postgres/migrations"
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
	if err := store.RegisterLegacyNetworkLeases(ctx); err != nil {
		lockPool.Close()
		pool.Close()
		return nil, fmt.Errorf("register legacy network leases: %w", err)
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
		{1, migrations.Initial, "701822161d832cff59fcb176e6c882974a4e94c8e18296ace0be3f68899287e9"},
		{2, migrations.ProviderInstanceKey, "be45247d4614872156552724dc6baa333ccb0d80292ac9e94acdb18c08096a8a"},
		{3, migrations.PersistenceContracts, "1105c98ae941d55a812b9fb6e43076d33167b87ec6c9086bf1f948398237b77c"},
		{4, migrations.JobIntentClaimToken, "ed44c875c119aaea3e1a061afae4a3cfacc6ca5b80c876288ec9bab24f87cbcb"},
		{5, migrations.JobIntentFailure, "e4b6e57cea9a7c00f9b844d069d522b19b71e5b87fcf5c0b83a4cd9e294fb63b"},
		{6, migrations.ScenarioBundles, "5baf7ff3813008109398bc830a2fed84d5b0f80b78a709613fbe1d486c474b49"},
		{7, migrations.Initializations, "9cba5faad9fe419b376498aff77c353348cee5b23f95ce60968e7006f000d40d"},
		{8, migrations.InitializationIntegrity, "6e690de4f44577a66a19a2666ccae3b2170e65d80994ede16cc498d5383c256e"},
		{9, migrations.SandboxInitializationLifecycle, "2145939c975bccb592cd8d3c35cc87001f32c08b45bf2ca3ad58e150ee18cbca"},
		{10, migrations.NetworkLeases, "b49730fefbca0f825ef2c8a03f741d8ddca34003a7ff8c5d8d79dfb76f4fae7b"},
		{11, migrations.SandboxDestroyLifecycle, "4d32b46b3d532b2d0db9d0616bda19cfb807717ad14e015119937a6d586f3d12"},
		{12, migrations.AccessLeases, "744a3bd206cf5a8a7c7a515f43f464a5cd2332f1574c337ccbfa79a8876bea5b"},
		{13, migrations.AccessProfiles, "38ff915ca0a16f0c6a4746b3166734aa486b13f040be33cb1f2ddfc31c3198b1"},
		{14, migrations.CompetitionConnections, "1d48142c4bb81d2f4933d36e7ea15445ce7cdc33539e05e3c09b1aa8f4075a9f"},
		{15, migrations.EncryptedAccessProfiles, "40bee82529576f273286002c5617cf6b41d83418b19e5deac2821528b161e89e"},
		{16, migrations.AccessClientAddressUniqueness, "d5c3b43db9e59c21518ae48128c96e20431a23bd60f66b051c46dafb0b207191"},
		{17, migrations.ConnectionOperations, "bd6943a7e24c1f7c13a59dfbef3191f4e3dff2d06c5316010732ec1c104fd69f"},
		{18, migrations.AccessProfileCleanups, "bc315c1b1e39e8c73b5182c23eb0b441a5d49e13375fa864943f522b57607bf1"},
		{19, migrations.CompetitionPilot, "26bbc24c4c27c012ab183dbd2283ea128cbdc16b8a2b1b735e68b88b5b687eb5"},
		{20, migrations.ObservationSources, "a3e6fc37976f07c05e840cd652284ed0bee4336632bb27bcb1e9158227adf0f7"},
		{21, migrations.PilotRecovery, "044c4ce605a9b3b5ef8154b690a4fe9b30d46ce82aee9ff797583d5c18597b8c"},
		{22, migrations.PilotRecoveryCorrections, "8beea7b034a944ea06528c431c0d2f899a1927ec5eeac2985e3ca2dd7f109ee7"},
		{23, migrations.CompetitionRevisionSnapshot, "84ddf6a4e03466884f0150a4ff78af7dde55d62b4b9a441e76aca4a3bc1947c4"},
		{24, migrations.ReusableNetworkLeaseHistory, "ed409b0f6af835b3ef60eda31e91a2e883e763165f1c1ee3e8c44bd2f25fcc56"},
		{25, migrations.PreparationAbort, "229d504c050726d92e6ce3b046c65810fe9b0517d5e3bdd4109fe75cbbf71ecf"},
		{26, migrations.CompetitionMetadataRetention, "e85697e869c0cb22d6878ffff201150f9739fabe6f6b7c968e67924093594039"},
		{27, migrations.InfrastructureEvidence, "db871c5b8e779e0778ad4405a913d24f2f37fe41d8ed87ced61e58e8110647d0"},
		{28, migrations.InfrastructureCPUPolicy, "257fbfb81f80a6a7666319e32d4a54e78837020993a04c8c5e6b151435313f85"},
		{29, migrations.CompetitionPreparationLanes, "b2a4e88ef88b39c458b0a5668ad63f542d60c4d5b514a22cc3919c1173617a76"},
		{30, migrations.CompetitionEndRetention, "c30090a19f0d38ca5fdf73ecef628aa147a01efcc480121c0a83677a24ed0520"},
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
			if storedChecksum == nil {
				if _, err := tx.Exec(ctx, `UPDATE schema_migrations SET checksum=$1 WHERE version=$2 AND checksum IS NULL`, checksum, migration.version); err != nil {
					return fmt.Errorf("backfill migration checksum %d: %w", migration.version, err)
				}
			} else if *storedChecksum != checksum && !(migration.version == 21 && *storedChecksum == "9000402774856476cc36439c80898d701633b621b18f1e58da893f971cdf5df6") {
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
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM network_lease_backfills`)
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
