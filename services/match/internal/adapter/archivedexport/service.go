package archivedexport

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationread"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrUnavailable = errors.New("archived export unavailable")

type Job struct {
	ID             string     `json:"id"`
	CampaignID     string     `json:"campaign_id"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	ArtifactBytes  *int64     `json:"artifact_bytes,omitempty"`
	ArtifactSHA256 *string    `json:"artifact_sha256,omitempty"`
	Failure        *string    `json:"failure,omitempty"`
}

type Service struct {
	resolver    observationread.Resolver
	pool        *pgxpool.Pool
	reader      observationexport.Reader
	archiveRoot string
	root        string
	ownerUID    int
	ownerGID    int
}

func New(pool *pgxpool.Pool, archiveRoot, exportRoot string) *Service {
	return &Service{pool: pool, reader: observationexportarchive.NewReader(archiveRoot), archiveRoot: archiveRoot, root: exportRoot, ownerUID: -1, ownerGID: -1}
}

func (s *Service) WithCompressedRoot(root string) *Service {
	s.resolver.CompressedRoot = root
	s.reader = observationexportarchive.NewReader(s.archiveRoot).WithCompressedRoot(root)
	return s
}

func (s *Service) WithArtifactOwner(uid, gid int) *Service {
	s.ownerUID, s.ownerGID = uid, gid
	return s
}

func (s *Service) Create(ctx context.Context, campaignID, userID string) (Job, error) {
	if s.root == "" {
		return Job{}, ErrUnavailable
	}
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO archived_exports(campaign_id,requested_by)
		SELECT c.id,$2::uuid FROM campaigns c WHERE c.id=$1 AND c.state='archived'
		AND NOT EXISTS (SELECT 1 FROM assignments a LEFT JOIN assignment_cleanup ac ON ac.assignment_id=a.id
		WHERE a.campaign_id=c.id AND COALESCE(ac.state,'pending')<>'complete')
		ON CONFLICT DO NOTHING RETURNING id`, campaignID, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		var valid bool
		if err := s.pool.QueryRow(ctx, `SELECT state='archived' AND NOT EXISTS(SELECT 1 FROM assignments a LEFT JOIN assignment_cleanup ac ON ac.assignment_id=a.id WHERE a.campaign_id=$1 AND COALESCE(ac.state,'pending')<>'complete') FROM campaigns WHERE id=$1`, campaignID).Scan(&valid); err != nil || !valid {
			return Job{}, ErrUnavailable
		}
		if err := s.pool.QueryRow(ctx, `SELECT id FROM archived_exports WHERE campaign_id=$1 AND status IN ('queued','running','ready')`, campaignID).Scan(&id); err != nil {
			return Job{}, ErrUnavailable
		}
		err = nil
	}
	if err != nil {
		return Job{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) List(ctx context.Context, campaignID string) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,campaign_id,status,created_at,finished_at,artifact_bytes,artifact_sha256,failure FROM archived_exports WHERE campaign_id=$1 ORDER BY created_at DESC,id DESC`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var job Job
		if err := rows.Scan(&job.ID, &job.CampaignID, &job.Status, &job.CreatedAt, &job.FinishedAt, &job.ArtifactBytes, &job.ArtifactSHA256, &job.Failure); err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

func (s *Service) Get(ctx context.Context, id string) (Job, error) {
	var job Job
	err := s.pool.QueryRow(ctx, `SELECT id,campaign_id,status,created_at,finished_at,artifact_bytes,artifact_sha256,failure FROM archived_exports WHERE id=$1`, id).Scan(&job.ID, &job.CampaignID, &job.Status, &job.CreatedAt, &job.FinishedAt, &job.ArtifactBytes, &job.ArtifactSHA256, &job.Failure)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrUnavailable
	}
	return job, err
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Service) IssueDownloadToken(ctx context.Context, id string) (string, time.Time, error) {
	job, err := s.Get(ctx, id)
	if err != nil || job.Status != "ready" || job.ArtifactBytes == nil || job.ArtifactSHA256 == nil {
		return "", time.Time{}, ErrUnavailable
	}
	info, err := os.Stat(filepath.Join(s.root, id+".zip"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != *job.ArtifactBytes || info.Mode().Perm()&0222 != 0 {
		_, _ = s.pool.Exec(ctx, `UPDATE archived_exports SET status='failed',failure='artifact unavailable',finished_at=now() WHERE id=$1 AND status='ready'`, id)
		return "", time.Time{}, ErrUnavailable
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	expires := time.Now().Add(10 * time.Minute)
	tag, err := s.pool.Exec(ctx, `UPDATE archived_exports SET download_token_hash=$2,download_token_expires_at=$3 WHERE id=$1 AND status='ready'`, id, tokenHash(token), expires)
	if err != nil {
		return "", time.Time{}, err
	}
	if tag.RowsAffected() == 0 {
		return "", time.Time{}, ErrUnavailable
	}
	return token, expires, nil
}

func (s *Service) OpenArtifact(ctx context.Context, id, token string) (*os.File, Job, error) {
	if token == "" {
		return nil, Job{}, ErrUnavailable
	}
	var valid bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM archived_exports WHERE id=$1 AND status='ready' AND download_token_hash=$2 AND download_token_expires_at>now())`, id, tokenHash(token)).Scan(&valid)
	if err != nil || !valid {
		return nil, Job{}, ErrUnavailable
	}
	job, err := s.Get(ctx, id)
	if err != nil || job.ArtifactBytes == nil || job.ArtifactSHA256 == nil {
		return nil, Job{}, ErrUnavailable
	}
	f, err := os.Open(filepath.Join(s.root, job.ID+".zip"))
	if err != nil {
		return nil, Job{}, err
	}
	st, err := f.Stat()
	if err != nil || st.Size() != *job.ArtifactBytes || !st.Mode().IsRegular() || st.Mode().Perm()&0222 != 0 {
		f.Close()
		return nil, Job{}, ErrUnavailable
	}
	return f, job, nil
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	// The gateway may start while the control plane is still applying migrations.
	for {
		_, err := s.pool.Exec(ctx, `UPDATE archived_exports SET status='queued',started_at=NULL WHERE status='running'`)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
	for {
		if err := s.ProcessNext(ctx); err != nil && ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) ProcessNext(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, campaignID string
	err = tx.QueryRow(ctx, `SELECT id,campaign_id FROM archived_exports WHERE status='queued' ORDER BY created_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &campaignID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE archived_exports SET status='running',started_at=now(),failure=NULL WHERE id=$1`, id); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	bytes, digest, err := s.build(ctx, id, campaignID)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE archived_exports SET status='failed',finished_at=now(),failure=$2 WHERE id=$1`, id, err.Error())
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE archived_exports SET status='ready',finished_at=now(),artifact_bytes=$2,artifact_sha256=$3 WHERE id=$1`, id, bytes, digest)
	return err
}

type entryDigest struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type checksumWriter struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (w *checksumWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.h.Write(p[:n])
	w.n += int64(n)
	return n, err
}

func (s *Service) build(ctx context.Context, id, campaignID string) (int64, string, error) {
	if err := os.MkdirAll(s.root, 0755); err != nil {
		return 0, "", err
	}
	if s.ownerUID >= 0 {
		if err := os.Chmod(s.root, 0755); err != nil {
			return 0, "", err
		}
	}
	f, err := os.CreateTemp(s.root, ".archive-*.zip")
	if err != nil {
		return 0, "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return 0, "", err
	}
	zipWriter := zip.NewWriter(f)
	digests := []entryDigest{}
	add := func(name string, write func(io.Writer) error) error {
		entry, err := zipWriter.Create(name)
		if err != nil {
			return err
		}
		checked := &checksumWriter{w: entry, h: sha256.New()}
		if err := write(checked); err != nil {
			return err
		}
		digests = append(digests, entryDigest{Path: name, Bytes: checked.n, SHA256: hex.EncodeToString(checked.h.Sum(nil))})
		return nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback(ctx)
	for _, table := range exportTables {
		if err := add("data/"+table.name+".jsonl", func(w io.Writer) error {
			rows, err := tx.Query(ctx, table.query, campaignID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var raw []byte
				if err := rows.Scan(&raw); err != nil {
					return err
				}
				if _, err := w.Write(append(raw, '\n')); err != nil {
					return err
				}
			}
			return rows.Err()
		}); err != nil {
			return 0, "", fmt.Errorf("export %s: %w", table.name, err)
		}
	}
	rows, err := tx.Query(ctx, `SELECT g.topology FROM assignment_generations g JOIN assignments a ON a.id=g.assignment_id WHERE a.campaign_id=$1 ORDER BY a.id,g.generation`, campaignID)
	if err != nil {
		return 0, "", err
	}
	var topologies []string
	for rows.Next() {
		var topology string
		if err := rows.Scan(&topology); err != nil {
			rows.Close()
			return 0, "", err
		}
		topologies = append(topologies, topology)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, "", err
	}
	var assignments int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1`, campaignID).Scan(&assignments); err != nil {
		return 0, "", err
	}
	if len(topologies) < assignments {
		return 0, "", errors.New("assignment generation history is incomplete")
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, "", err
	}
	for _, topology := range topologies {
		stream, err := s.reader.Open(ctx, topology, nil, observationexport.Position{})
		if err != nil {
			return 0, "", fmt.Errorf("observation %s: %w", topology, err)
		}
		snapshot := stream.Snapshot()
		for {
			_, err = stream.Next(ctx)
			if errors.Is(err, io.EOF) {
				err = nil
				break
			}
			if err != nil {
				break
			}
		}
		closeErr := stream.Close()
		if err != nil || closeErr != nil {
			return 0, "", fmt.Errorf("observation %s: %w", topology, errors.Join(err, closeErr))
		}
		manifest, err := observationarchive.Load(s.archiveRoot, topology)
		if err != nil || !sameSnapshot(manifest, snapshot) {
			return 0, "", fmt.Errorf("observation %s: archive changed", topology)
		}
		root, err := os.OpenRoot(filepath.Join(s.archiveRoot, "observations", topology))
		if err != nil {
			return 0, "", err
		}
		for _, segment := range manifest.Segments {
			segment := segment
			if err := add("observations/"+topology+"/"+segment.File, func(w io.Writer) error {
				logical, err := s.resolver.Open(ctx, root, topology, segment)
				if err != nil {
					return err
				}
				defer logical.Close()
				n, err := io.Copy(w, io.NewSectionReader(logical, 0, segment.Bytes))
				if err != nil {
					return err
				}
				if n != segment.Bytes {
					return errors.New("incomplete logical segment")
				}
				return nil
			}); err != nil {
				root.Close()
				return 0, "", err
			}
		}
		manifestInfo, err := root.Lstat("manifest.json")
		if err != nil || !manifestInfo.Mode().IsRegular() {
			root.Close()
			return 0, "", fmt.Errorf("observation %s: invalid manifest", topology)
		}
		if err := add("observations/"+topology+"/manifest.json", func(w io.Writer) error {
			return copyCommitted(root, "manifest.json", manifestInfo.Size(), w)
		}); err != nil {
			root.Close()
			return 0, "", err
		}
		root.Close()
		after, err := observationarchive.Load(s.archiveRoot, topology)
		if err != nil || !sameSnapshot(after, snapshot) {
			return 0, "", fmt.Errorf("observation %s: archive changed during export", topology)
		}
	}
	manifest := map[string]any{"version": 1, "campaign_id": campaignID, "entries": digests, "observation_topologies": len(topologies)}
	manifestEntry, err := zipWriter.Create("manifest.json")
	if err != nil {
		return 0, "", err
	}
	if err := json.NewEncoder(manifestEntry).Encode(manifest); err != nil {
		return 0, "", err
	}
	if err := zipWriter.Close(); err != nil {
		return 0, "", err
	}
	if err := f.Sync(); err != nil {
		return 0, "", err
	}
	if err := f.Close(); err != nil {
		return 0, "", err
	}
	final := filepath.Join(s.root, id+".zip")
	if err := os.Rename(f.Name(), final); err != nil {
		return 0, "", err
	}
	dir, err := os.Open(s.root)
	if err != nil {
		return 0, "", err
	}
	err = dir.Sync()
	dir.Close()
	if err != nil {
		return 0, "", err
	}
	artifact, err := os.Open(final)
	if err != nil {
		return 0, "", err
	}
	defer artifact.Close()
	h := sha256.New()
	n, err := io.Copy(h, artifact)
	if err != nil {
		return 0, "", err
	}
	if err := os.Chmod(final, 0440); err != nil {
		return 0, "", err
	}
	if s.ownerUID >= 0 {
		if err := os.Chown(final, s.ownerUID, s.ownerGID); err != nil {
			return 0, "", err
		}
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func sameSnapshot(manifest observationarchive.Manifest, snapshot observationexport.Snapshot) bool {
	if manifest.Version != 1 || len(manifest.Segments) == 0 {
		return false
	}
	tail := manifest.Segments[len(manifest.Segments)-1]
	raw, err := json.Marshal(manifest.Segments)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(raw)
	return tail.Sequence == snapshot.TailSequence && tail.Bytes == snapshot.TailBytes && hex.EncodeToString(digest[:]) == snapshot.PrefixDigest
}

func copyCommitted(root *os.Root, name string, size int64, target io.Writer) error {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() < size {
		return errors.New("committed archive file missing or truncated")
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	n, err := io.CopyN(target, file, size)
	if err != nil || n != size {
		return errors.New("committed archive file truncated during export")
	}
	return nil
}
