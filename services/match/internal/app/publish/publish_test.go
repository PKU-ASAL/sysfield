package publish_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/publish"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// fakeStore is an in-memory ScenarioStore. It is idempotent the way the real
// postgres store is: a second save of the same revision_id overwrites the map
// entry and never errors.
type fakeStore struct {
	saved []savedScenario
	byID  map[string]savedScenario
}

type savedScenario struct {
	rev   scenario.Revision
	flags []campaign.FlagSpec
}

func newFakeStore() *fakeStore {
	return &fakeStore{byID: map[string]savedScenario{}}
}

func (s *fakeStore) SaveScenario(_ context.Context, rev scenario.Revision, flags []campaign.FlagSpec) error {
	record := savedScenario{rev: rev, flags: flags}
	s.saved = append(s.saved, record)
	s.byID[rev.RevisionID] = record
	return nil
}

func (s *fakeStore) GetScenario(_ context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error) {
	record, ok := s.byID[revisionID]
	if !ok {
		return scenario.Revision{}, nil, errors.New("fake store: scenario not found")
	}
	return record.rev, record.flags, nil
}

// fakePublisher records the tree it was handed and returns a fixed revision.
type fakePublisher struct {
	got      map[string][]byte
	revision string
	err      error
}

func (p *fakePublisher) Publish(_ context.Context, files map[string][]byte) (string, error) {
	p.got = files
	if p.err != nil {
		return "", p.err
	}
	return p.revision, nil
}

func TestPublishRejectsIncompleteBundle(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	u := publish.New(store, publisher, publish.ClockFunc(time.Now))

	_, err := u.Publish(t.Context(), scenario.BundleFiles{
		"canary.yaml": []byte("canary:\n  flags:\n    - name: flag\n"),
	}, nil, []campaign.FlagSpec{{Name: "flag"}})

	require.ErrorIs(t, err, scenario.ErrIncompleteBundle)
	require.Nil(t, publisher.got, "a bundle with no sysbox/ subtree must never reach the publisher")
	require.Empty(t, store.saved)
}

func TestPublishRejectsMissingVisibilityPolicy(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	u := publish.New(store, publisher, publish.ClockFunc(time.Now))

	_, err := u.Publish(t.Context(), scenario.BundleFiles{
		"sysbox/main.hcl": []byte("resource \"sysbox_node\" \"web\" {}"),
	}, nil, nil)

	require.Error(t, err)
	require.Nil(t, publisher.got, "invalid metadata must not reach the topology publisher")
	require.Empty(t, store.saved)
}

func TestPublishExtractsSysboxSubtreeAndStoresRevision(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	fixed := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	u := publish.New(store, publisher, publish.ClockFunc(func() time.Time { return fixed }))

	files := scenario.BundleFiles{
		"sysbox/main.hcl":         []byte("check \"web_up\" { assert { condition = true } }\nvariable \"flag\" { sensitive = true }"),
		"sysbox/files/static.txt": []byte("static"),
		"canary.yaml":             []byte("canary:\n  flags:\n    - name: flag\n"),
		"metadata.yaml":           []byte("name: demo\ncontestant_view: full\ncontestant_observation: assignment\n"),
	}
	metadata := map[string]string{"name": "demo", "contestant_view": "full", "contestant_observation": "assignment"}

	rev, err := u.Publish(t.Context(), files, metadata, []campaign.FlagSpec{{Name: "flag"}})
	require.NoError(t, err)

	// The publisher receives only the re-rooted sysbox subtree, never the
	// competition-side metadata files.
	require.Equal(t, map[string][]byte{
		"main.hcl":         []byte("check \"web_up\" { assert { condition = true } }\nvariable \"flag\" { sensitive = true }"),
		"files/static.txt": []byte("static"),
	}, publisher.got)

	require.Equal(t, "sha256:sysbox-rev", rev.BundleRef)
	require.Equal(t, scenario.ComputeDigest(files), rev.Digest)
	require.Equal(t, rev.Digest, rev.RevisionID, "revision_id must equal the content-addressed digest")
	require.True(t, rev.PublishedAt.Equal(fixed), "published_at must come from the injected clock")

	require.Len(t, store.saved, 1)
	require.Equal(t, []campaign.FlagSpec{{Name: "flag"}}, store.saved[0].flags)
	require.Equal(t, metadata, store.saved[0].rev.Metadata)
}

func TestPublishRejectsBundleWithoutChecks(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	u := publish.New(store, publisher, publish.ClockFunc(time.Now))

	_, err := u.Publish(t.Context(), scenario.BundleFiles{
		"sysbox/main.hcl": []byte("resource \"sysbox_node\" \"web\" {}\n"),
		"metadata.yaml":   []byte("name: a\ncontestant_view: full\ncontestant_observation: assignment\n"),
	}, map[string]string{"name": "a", "contestant_view": "full", "contestant_observation": "assignment"}, nil)

	require.ErrorIs(t, err, scenario.ErrNoChecks)
	require.ErrorIs(t, err, scenario.ErrIncompleteBundle)
	require.Nil(t, publisher.got, "a bundle without checks must never reach the publisher")
	require.Empty(t, store.saved)
}

func TestPublishIsIdempotent(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	u := publish.New(store, publisher, publish.ClockFunc(time.Now))

	files := scenario.BundleFiles{
		"sysbox/main.hcl": []byte("check \"web_up\" { assert { condition = true } }\nresource \"sysbox_node\" \"web\" {}"),
		"metadata.yaml":   []byte("name: a\ncontestant_view: full\ncontestant_observation: assignment\n"),
	}

	metadata := map[string]string{"name": "a", "contestant_view": "full", "contestant_observation": "assignment"}
	first, err := u.Publish(t.Context(), files, metadata, nil)
	require.NoError(t, err)
	second, err := u.Publish(t.Context(), files, metadata, nil)
	require.NoError(t, err)

	require.Equal(t, first.RevisionID, second.RevisionID, "same bundle must yield the same revision_id")
	require.Equal(t, first.Digest, second.Digest)
}

func TestPublishRejectsUnsafePathsBeforeExternalIO(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{revision: "sha256:sysbox-rev"}
	u := publish.New(store, publisher, publish.ClockFunc(time.Now))
	_, err := u.Publish(t.Context(), scenario.BundleFiles{
		"sysbox/main.hcl": []byte("topology {}"), "sysbox/../escape": []byte("bad"),
	}, map[string]string{"contestant_view": "full", "contestant_observation": "assignment"}, nil)
	require.ErrorIs(t, err, scenario.ErrIncompleteBundle)
	require.Nil(t, publisher.got)
	require.Empty(t, store.saved)
}
