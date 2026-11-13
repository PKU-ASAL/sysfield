package postgres_test

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/archivedexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestArchivedExportContainsVerifiedCanonicalObservations(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateClosed, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `INSERT INTO flag_submissions(campaign_id,team_id,subject_id,assignment_id,generation,input_digest,result,score_delta) VALUES($1,$2,'test-user',$3,0,repeat('0',64),'incorrect',0)`, f.CampaignID, f.TeamID, f.AssignmentID)
	require.NoError(t, err)
	var adminID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('export admin','admin','approved') RETURNING id`).Scan(&adminID))
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignment_generations(assignment_id,generation,topology) VALUES($1,0,$2)`, f.AssignmentID, topology)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignment_cleanup(assignment_id,state,completed_at) VALUES($1,'complete',now())`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	archiveRoot, exportRoot := t.TempDir(), t.TempDir()
	writer := observationarchive.NewWriter(archiveRoot, 1<<20, 1)
	require.NoError(t, writer.Append(topology, `{"type":"test"}`))
	seal, err := writer.Seal(topology, 1)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	source, err := os.OpenRoot(filepath.Join(archiveRoot, "observations", topology))
	require.NoError(t, err)
	defer source.Close()
	compressed := t.TempDir()
	out := filepath.Join(compressed, topology)
	require.NoError(t, os.Mkdir(out, 0700))
	_, err = observationcompression.CompressSealedSegment(ctx, source, out, seal)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(archiveRoot, "observations", topology, seal.File)))
	service := archivedexport.New(pool, archiveRoot, exportRoot).WithCompressedRoot(compressed)
	job, err := service.Create(ctx, f.CampaignID, adminID)
	require.NoError(t, err)
	require.Equal(t, "queued", job.Status)
	retry, err := service.Create(ctx, f.CampaignID, adminID)
	require.NoError(t, err)
	require.Equal(t, job.ID, retry.ID)
	jobs, err := service.List(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.NoError(t, service.ProcessNext(ctx))
	job, err = service.Get(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "ready", job.Status, job.Failure)
	require.NotNil(t, job.ArtifactSHA256)
	token, _, err := service.IssueDownloadToken(ctx, job.ID)
	require.NoError(t, err)
	file, _, err := service.OpenArtifact(ctx, job.ID, token)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	zipFile, err := zip.OpenReader(filepath.Join(exportRoot, job.ID+".zip"))
	require.NoError(t, err)
	defer zipFile.Close()
	found := map[string]string{}
	for _, entry := range zipFile.File {
		r, err := entry.Open()
		require.NoError(t, err)
		contents, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		found[entry.Name] = string(contents)
	}
	require.Contains(t, found, "manifest.json")
	require.Contains(t, found, "data/score_awards.jsonl")
	require.Contains(t, found["data/flag_submissions.jsonl"], `"incorrect"`)
	require.Contains(t, found["data/flag_submission_history_metadata.jsonl"], `"complete_since"`)
	var metadata struct {
		CampaignID    string    `json:"campaign_id"`
		CompleteSince time.Time `json:"complete_since"`
	}
	require.NoError(t, json.Unmarshal([]byte(found["data/flag_submission_history_metadata.jsonl"]), &metadata))
	var boundary time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT applied_at FROM public.schema_migrations WHERE name='030_submission_audit.sql'`).Scan(&boundary))
	require.Equal(t, f.CampaignID, metadata.CampaignID)
	require.True(t, boundary.Equal(metadata.CompleteSince))
	require.Contains(t, found, "data/assignment_events.jsonl")
	require.Contains(t, found, "observations/"+topology+"/manifest.json")
	require.Contains(t, found, "observations/"+topology+"/events-00000000000000000001.jsonl")
	require.Contains(t, found["observations/"+topology+"/events-00000000000000000001.jsonl"], `"type":"test"`)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal([]byte(found["manifest.json"]), &manifest))
	require.Equal(t, f.CampaignID, manifest["campaign_id"])
	_, err = os.Stat(filepath.Join(exportRoot, job.ID+".zip"))
	require.NoError(t, err)
	artifactPath := filepath.Join(exportRoot, job.ID+".zip")
	info, err := os.Stat(artifactPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0440), info.Mode().Perm())
	require.NoError(t, os.Chmod(artifactPath, 0640))
	_, _, err = service.OpenArtifact(ctx, job.ID, token)
	require.ErrorIs(t, err, archivedexport.ErrUnavailable)
	_, _, err = service.IssueDownloadToken(ctx, job.ID)
	require.ErrorIs(t, err, archivedexport.ErrUnavailable)
	job, err = service.Get(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", job.Status)
}

func TestArchivedExportFailsOnMissingCanonicalObservation(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateClosed, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `INSERT INTO flag_submissions(campaign_id,team_id,subject_id,assignment_id,generation,input_digest,result,score_delta) VALUES($1,$2,'test-user',$3,0,repeat('0',64),'incorrect',0)`, f.CampaignID, f.TeamID, f.AssignmentID)
	require.NoError(t, err)
	var adminID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('export admin','admin','approved') RETURNING id`).Scan(&adminID))
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignment_generations(assignment_id,generation,topology) VALUES($1,0,$2)`, f.AssignmentID, topology)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignment_cleanup(assignment_id,state,completed_at) VALUES($1,'complete',now())`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	service := archivedexport.New(pool, t.TempDir(), t.TempDir())
	job, err := service.Create(ctx, f.CampaignID, adminID)
	require.NoError(t, err)
	require.Error(t, service.ProcessNext(ctx))
	job, err = service.Get(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", job.Status)
	_, _, err = service.IssueDownloadToken(ctx, job.ID)
	require.ErrorIs(t, err, archivedexport.ErrUnavailable)
	retry, err := service.Create(ctx, f.CampaignID, adminID)
	require.NoError(t, err)
	require.NotEqual(t, job.ID, retry.ID)
}
