package scenario_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

func TestComputeDigestIsOrderIndependent(t *testing.T) {
	files := scenario.BundleFiles{
		"sysbox/main.hcl":       []byte("topology {}"),
		"sysbox/files/setup.sh": []byte("#!/bin/sh\necho hi"),
		"canary.yaml":           []byte("key: flag"),
		"metadata.yaml":         []byte("title: demo"),
	}

	// Go randomizes map iteration order per run, so calling ComputeDigest many
	// times over the same map value exercises many different iteration orders
	// without needing to construct the map by hand in different sequences.
	first := scenario.ComputeDigest(files)
	require.NotEmpty(t, first)
	for i := 0; i < 20; i++ {
		require.Equal(t, first, scenario.ComputeDigest(files), "digest must not depend on map iteration order")
	}
}

func TestComputeDigestChangesWithContent(t *testing.T) {
	base := scenario.BundleFiles{"sysbox/main.hcl": []byte("a")}
	changed := scenario.BundleFiles{"sysbox/main.hcl": []byte("b")}

	require.NotEqual(t, scenario.ComputeDigest(base), scenario.ComputeDigest(changed))
}

func TestComputeDigestDistinguishesPathContentBoundary(t *testing.T) {
	// Without an unambiguous encoding, {"ab": "c"} and {"a": "bc"} could hash to
	// the same bytes if path and content were simply concatenated.
	first := scenario.BundleFiles{"ab": []byte("c")}
	second := scenario.BundleFiles{"a": []byte("bc")}

	require.NotEqual(t, scenario.ComputeDigest(first), scenario.ComputeDigest(second))
}

func TestComputeDigestIsStableAcrossEquivalentMaps(t *testing.T) {
	a := scenario.BundleFiles{"x": []byte("1"), "y": []byte("2")}
	b := scenario.BundleFiles{}
	b["y"] = []byte("2")
	b["x"] = []byte("1")

	require.Equal(t, scenario.ComputeDigest(a), scenario.ComputeDigest(b))
}

func TestValidateShapeRequiresANonEmptySysboxDirectory(t *testing.T) {
	for name, files := range map[string]scenario.BundleFiles{
		"missing entirely": {"metadata.yaml": []byte("title: x")},

		"empty bundle": {},
	} {
		t.Run(name, func(t *testing.T) {
			err := scenario.ValidateShape(files)
			require.Error(t, err)
			require.True(t, errors.Is(err, scenario.ErrIncompleteBundle))

			var shapeErr *scenario.ShapeError
			require.True(t, errors.As(err, &shapeErr))
			require.Contains(t, shapeErr.Missing, scenario.TopologyDirectoryPrefix)
		})
	}
}

func TestValidateShapeAcceptsSysboxAloneAndAllCompetitionFilesOmitted(t *testing.T) {
	files := scenario.BundleFiles{
		"sysbox/main.hcl": []byte("topology {}"),
	}
	require.NoError(t, scenario.ValidateShape(files))
}

func TestValidateShapeAcceptsSysboxPlusOptionalCompetitionFiles(t *testing.T) {
	files := scenario.BundleFiles{
		"sysbox/main.hcl":  []byte("topology {}"),
		"canary.yaml":      []byte("key: flag"),
		"observation.yaml": []byte("source: tetragon"),
		"metadata.yaml":    []byte("title: demo"),
	}
	require.NoError(t, scenario.ValidateShape(files))
}

func TestNewRevisionComputesDigestAndClonesMetadata(t *testing.T) {
	files := scenario.BundleFiles{"sysbox/main.hcl": []byte("topology {}")}
	metadata := map[string]string{"title": "demo"}
	publishedAt := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)

	rev, err := scenario.NewRevision("rev-1", "s3://bundles/rev-1.tar", files, metadata, publishedAt)
	require.NoError(t, err)

	require.Equal(t, "rev-1", rev.RevisionID)
	require.Equal(t, "s3://bundles/rev-1.tar", rev.BundleRef)
	require.Equal(t, publishedAt, rev.PublishedAt)
	require.Equal(t, scenario.ComputeDigest(files), rev.Digest)
	require.Equal(t, metadata, rev.Metadata)

	// Mutating the caller's map afterward must not reach into the revision:
	// a published revision is immutable.
	metadata["title"] = "tampered"
	require.Equal(t, "demo", rev.Metadata["title"])
}

func TestNewRevisionRejectsAnIncompleteBundle(t *testing.T) {
	_, err := scenario.NewRevision("rev-1", "s3://bundles/rev-1.tar", scenario.BundleFiles{}, nil, time.Now())
	require.Error(t, err)
	require.True(t, errors.Is(err, scenario.ErrIncompleteBundle))
}

func TestNewRevisionRejectsEmptyIdentity(t *testing.T) {
	files := scenario.BundleFiles{"sysbox/main.hcl": []byte("topology {}")}

	for name, testCase := range map[string]struct {
		revisionID, bundleRef string
	}{
		"empty revision id": {"", "s3://bundles/x"},
		"empty bundle ref":  {"rev-1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := scenario.NewRevision(testCase.revisionID, testCase.bundleRef, files, nil, time.Now())
			require.Error(t, err)
			require.True(t, errors.Is(err, scenario.ErrInvalidRevision))
		})
	}
}

func TestValidateShapeRejectsMissingOrEmptyRootTopology(t *testing.T) {
	for name, files := range map[string]scenario.BundleFiles{
		"only assets": {"sysbox/files/setup.sh": []byte("echo hi")},
		"only module": {"sysbox/modules/main.hcl": []byte("topology {}")},
		"empty root":  {"sysbox/main.hcl": []byte(" \n\t")},
	} {
		t.Run(name, func(t *testing.T) { require.ErrorIs(t, scenario.ValidateShape(files), scenario.ErrIncompleteBundle) })
	}
	require.NoError(t, scenario.ValidateShape(scenario.BundleFiles{"sysbox/field.sysbox.hcl": []byte("topology {}")}))
}

func TestValidateShapeRejectsUnsafePathsEvenWithValidTopology(t *testing.T) {
	for _, path := range []string{"", ".", "..", "/etc/passwd", "../outside", "sysbox/../escape", "sysbox/./main.hcl", "sysbox//main.hcl", "sysbox/", `sysbox\main.hcl`, "C:/windows/file", "sysbox/C:/file", "sysbox/a\x00b", "sysbox/a\nb", "sysbox/files", "sysbox/main.hcl/child"} {
		t.Run(path, func(t *testing.T) {
			files := scenario.BundleFiles{"sysbox/main.hcl": []byte("topology {}"), "sysbox/files/asset.txt": []byte("asset"), path: []byte("bad")}
			for i := 0; i < 20; i++ {
				require.ErrorIs(t, scenario.ValidateShape(files), scenario.ErrIncompleteBundle)
			}
		})
	}
	require.NoError(t, scenario.ValidateShape(scenario.BundleFiles{"sysbox/main.hcl": []byte("topology {}"), "sysbox/files/中文 文件.txt": []byte("ok")}))
}
