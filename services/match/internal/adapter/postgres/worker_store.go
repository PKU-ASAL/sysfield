package postgres

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workerKeyLabel domain-separates the token key from every other key derived from the master key.
const workerKeyLabel = "sysfield-worker-token-key-v1"

// ErrWorkerSecrets means the stored tokens could not be opened: the database and SYSFIELD_MASTER_KEY do not
// belong together. It is never worked around, because guessing a registry is how a worker gets the wrong token.
var ErrWorkerSecrets = errors.New("worker tokens cannot be decrypted: SYSFIELD_MASTER_KEY does not match this database")

var (
	ErrWorkerNotFound    = errors.New("worker is not registered")
	ErrWorkerExists      = errors.New("worker is already registered")
	ErrWorkerTransition  = errors.New("that state change is not allowed")
	ErrWorkerVersion     = errors.New("worker changed since it was read; retry")
	ErrWorkerRegistryOld = errors.New("the worker registry already has workers")
)

// WorkerStore keeps the worker registry. Tokens are sealed with AES-256-GCM under a key derived from the master
// key, with the worker's name as associated data so a blob cannot be moved to another row.
type WorkerStore struct {
	pool *pgxpool.Pool
	aead cipher.AEAD
}

func NewWorkerStore(pool *pgxpool.Pool, masterKey []byte) (*WorkerStore, error) {
	if len(masterKey) < 32 {
		return nil, errors.New("worker store needs the 32-byte master key")
	}
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte(workerKeyLabel))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &WorkerStore{pool: pool, aead: aead}, nil
}

type workerSecrets struct {
	Sysbox      string `json:"sysbox"`
	Gateway     string `json:"gateway"`
	Observation string `json:"observation,omitempty"`
}

func (s *WorkerStore) seal(e workerregistry.Entry) ([]byte, error) {
	plain, err := json.Marshal(workerSecrets{e.RuntimeToken, e.GatewayToken, e.ObservationToken})
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, []byte(e.Name)), nil
}

func (s *WorkerStore) open(name string, blob []byte) (workerSecrets, error) {
	var out workerSecrets
	if len(blob) < s.aead.NonceSize() {
		return out, ErrWorkerSecrets
	}
	plain, err := s.aead.Open(nil, blob[:s.aead.NonceSize()], blob[s.aead.NonceSize():], []byte(name))
	if err != nil || json.Unmarshal(plain, &out) != nil {
		return out, ErrWorkerSecrets
	}
	return out, nil
}

// Epoch is the counter that moves on every registry change.
func (s *WorkerStore) Epoch(ctx context.Context) (int64, error) {
	var epoch int64
	err := s.pool.QueryRow(ctx, `SELECT epoch FROM worker_registry_epoch`).Scan(&epoch)
	return epoch, err
}

const workerColumns = `name,state,capacity,sysbox_url,gateway_id,gateway_url,COALESCE(observation_url,''),inventory_url,secrets,state_reason,version`

// Snapshot reads every worker and the epoch it was read at in one transaction, so the two always agree.
func (s *WorkerStore) Snapshot(ctx context.Context) (workerregistry.Snapshot, error) {
	var snap workerregistry.Snapshot
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return snap, err
	}
	defer tx.Rollback(ctx)
	if err = tx.QueryRow(ctx, `SELECT epoch FROM worker_registry_epoch`).Scan(&snap.Epoch); err != nil {
		return snap, err
	}
	rows, err := tx.Query(ctx, `SELECT `+workerColumns+` FROM workers ORDER BY name`)
	if err != nil {
		return snap, err
	}
	defer rows.Close()
	for rows.Next() {
		var e workerregistry.Entry
		var state string
		var blob []byte
		if err = rows.Scan(&e.Name, &state, &e.Capacity, &e.RuntimeURL, &e.GatewayID, &e.GatewayURL, &e.ObservationURL, &e.InventoryURL, &blob, &e.Reason, &e.Version); err != nil {
			return snap, err
		}
		e.State = workerregistry.State(state)
		secrets, err := s.open(e.Name, blob)
		if err != nil {
			return snap, err
		}
		e.RuntimeToken, e.GatewayToken, e.ObservationToken = secrets.Sysbox, secrets.Gateway, secrets.Observation
		snap.Entries = append(snap.Entries, e)
	}
	return snap, rows.Err()
}

// Insert registers one worker in the state given (pending or active).
func (s *WorkerStore) Insert(ctx context.Context, e workerregistry.Entry, actor string) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if actor == "" {
		return errors.New("an actor is required")
	}
	if e.State != workerregistry.Pending && e.State != workerregistry.Active {
		return ErrWorkerTransition
	}
	blob, err := s.seal(e)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO workers(name,state,capacity,sysbox_url,gateway_id,gateway_url,observation_url,inventory_url,secrets,state_changed_by,created_by,state_reason)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10,$10,$11)`,
		e.Name, string(e.State), e.Capacity, e.RuntimeURL, e.GatewayID, e.GatewayURL, e.ObservationURL, e.InventoryURL, blob, actor, e.Reason)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return ErrWorkerExists
		}
		return err
	}
	return nil
}

// ImportAll fills an empty registry in one transaction (used to move an environment-variable registry into the
// database). It refuses if any worker is already there: importing twice must never merge or overwrite.
func (s *WorkerStore) ImportAll(ctx context.Context, entries []workerregistry.Entry, actor string) error {
	if actor == "" || len(entries) == 0 {
		return errors.New("an actor and at least one worker are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var existing int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM workers`).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return ErrWorkerRegistryOld
	}
	for _, e := range entries {
		if err = e.Validate(); err != nil {
			return fmt.Errorf("worker %s: %w", e.Name, err)
		}
		blob, err := s.seal(e)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO workers(name,state,capacity,sysbox_url,gateway_id,gateway_url,observation_url,inventory_url,secrets,state_changed_by,created_by,state_reason)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10,$10,$11)`,
			e.Name, string(e.State), e.Capacity, e.RuntimeURL, e.GatewayID, e.GatewayURL, e.ObservationURL, e.InventoryURL, blob, actor, "imported from environment variables"); err != nil {
			return fmt.Errorf("worker %s: %w", e.Name, err)
		}
	}
	return tx.Commit(ctx)
}

// SetState moves a worker along the state machine. expectedVersion guards against two operators acting on a
// stale view; 0 skips the check.
func (s *WorkerStore) SetState(ctx context.Context, name string, to workerregistry.State, reason, actor string, expectedVersion int) error {
	if actor == "" || reason == "" {
		return errors.New("an actor and a reason are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var from string
	var version int
	if err = tx.QueryRow(ctx, `SELECT state,version FROM workers WHERE name=$1 FOR UPDATE`, name).Scan(&from, &version); errors.Is(err, pgx.ErrNoRows) {
		return ErrWorkerNotFound
	} else if err != nil {
		return err
	}
	if expectedVersion != 0 && expectedVersion != version {
		return ErrWorkerVersion
	}
	if !workerregistry.CanTransition(workerregistry.State(from), to) {
		return fmt.Errorf("%w: %s -> %s", ErrWorkerTransition, from, to)
	}
	if _, err = tx.Exec(ctx, `UPDATE workers SET state=$2,state_reason=$3,state_changed_by=$4,state_changed_at=clock_timestamp(),version=version+1 WHERE name=$1`, name, string(to), reason, actor); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetCapacity changes the worker's environment limit (0 leaves admission to the worker itself).
func (s *WorkerStore) SetCapacity(ctx context.Context, name string, capacity int, reason, actor string) error {
	if actor == "" || reason == "" || capacity < 0 {
		return errors.New("an actor, a reason and a non-negative capacity are required")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE workers SET capacity=$2,state_reason=$3,state_changed_by=$4,state_changed_at=clock_timestamp(),version=version+1 WHERE name=$1 AND state<>'retired'`, name, capacity, reason, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrWorkerNotFound
	}
	return nil
}

// Revision is a published scenario revision as the control plane recorded it: its content-addressed id and the
// runtime revision every worker must return for the same files.
type Revision struct {
	ID         string
	RuntimeRef string
}

// NeededRevisions lists the revisions a worker must hold to receive environments of any campaign that can still
// create them: draft, committed or open, and not retired from the campaign. Closed and archived campaigns do not
// create environments again, so they are left out.
func (s *WorkerStore) NeededRevisions(ctx context.Context) ([]Revision, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT sc.revision_id, sc.bundle_ref FROM scenarios sc
 JOIN campaign_scenarios cs ON cs.revision_id = sc.revision_id AND cs.retired_at IS NULL
 JOIN campaigns c ON c.id = cs.campaign_id AND c.state IN ('draft','committed','open')
 ORDER BY sc.revision_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Revision
	for rows.Next() {
		var r Revision
		if err := rows.Scan(&r.ID, &r.RuntimeRef); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
