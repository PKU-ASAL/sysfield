package canary_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestFlagInstanceOnlyMatchesCurrentTargetGeneration(t *testing.T) {
	i := canary.Instance{AssignmentID: "a", Generation: 1, ObjectiveKey: "flag", DerivationVersion: canary.GenerationV1, Digest: canary.Digest(strings.Repeat("a", 64))}
	require.NoError(t, i.Validate())
	require.True(t, i.IsCurrent("a", 1, "flag"))
	require.False(t, i.IsCurrent("a", 2, "flag"), "old instance cannot authorize a current submission")
	require.False(t, i.IsCurrent("a", 0, "flag"), "future instance cannot authorize a current submission")
	require.False(t, i.IsCurrent("other", 1, "flag"))
	require.False(t, i.IsCurrent("a", 1, "other"))
	for name, mutate := range map[string]func(*canary.Instance){
		"negative generation": func(i *canary.Instance) { i.Generation = -1 },
		"empty assignment":    func(i *canary.Instance) { i.AssignmentID = "" },
		"empty objective":     func(i *canary.Instance) { i.ObjectiveKey = "" },
		"unknown version":     func(i *canary.Instance) { i.DerivationVersion = "old" },
		"uppercase digest":    func(i *canary.Instance) { i.Digest = canary.Digest(strings.Repeat("A", 64)) },
		"missing digest":      func(i *canary.Instance) { i.Digest = "" },
		"invalid digest":      func(i *canary.Instance) { i.Digest = canary.Digest(strings.Repeat("z", 64)) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := i
			mutate(&bad)
			require.Error(t, bad.Validate())
			require.False(t, bad.IsCurrent(bad.AssignmentID, bad.Generation, bad.ObjectiveKey))
		})
	}
}

func TestDeriveInstancesPreservesOrderIndependentFingerprint(t *testing.T) {
	key := []byte("instance-key")
	first, digest, err := canary.DeriveInstances(key, "a", 0, []string{"b", "a"})
	require.NoError(t, err)
	again, same, err := canary.DeriveInstances(key, "a", 0, []string{"a", "b"})
	require.NoError(t, err)
	require.Equal(t, first, again)
	require.Equal(t, digest, same)
	next, changed, err := canary.DeriveInstances(key, "a", 1, []string{"a", "b"})
	require.NoError(t, err)
	require.NotEqual(t, digest, changed)
	require.NotEqual(t, first[0].Digest, next[0].Digest)
	for _, names := range [][]string{{"a", "a"}, {""}} {
		_, _, err := canary.DeriveInstances(key, "a", 0, names)
		require.Error(t, err)
	}
	_, _, err = canary.DeriveInstances(nil, "a", 0, []string{"a"})
	require.Error(t, err)
	_, _, err = canary.DeriveInstances(key, "a", -1, []string{"a"})
	require.Error(t, err)
	empty, fp, err := canary.DeriveInstances(nil, "a", 0, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Empty(t, fp)
}
