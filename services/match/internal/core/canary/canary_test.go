package canary_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

func TestGenerateValueIsUnguessableAndUnique(t *testing.T) {
	seen := make(map[canary.Value]bool)
	for i := 0; i < 1000; i++ {
		value, err := canary.GenerateValue()
		require.NoError(t, err)
		require.NotEmpty(t, value)
		require.Falsef(t, seen[value], "GenerateValue produced a repeat at iteration %d", i)
		seen[value] = true
	}
}

func TestDeriveValueIsDeterministicAndDistinct(t *testing.T) {
	key := []byte("master-key")
	first := canary.DeriveValue(key, "assign-1", 0, "flag")
	second := canary.DeriveValue(key, "assign-1", 0, "flag")
	require.Equal(t, first, second, "same (key, id) must yield the same value")

	require.NotEqual(t, first, canary.DeriveValue(key, "assign-2", 0, "flag"),
		"different assignment must yield a different value")
	require.NotEqual(t, first, canary.DeriveValue([]byte("other-key"), "assign-1", 0, "flag"),
		"different master key must yield a different value")
}

func TestDeriveValueIsVerifiableAgainstItsDigest(t *testing.T) {
	key := []byte("master-key")
	value := canary.DeriveValue(key, "assign-1", 0, "flag")
	digest := canary.ComputeDigest(key, value)
	require.True(t, canary.Verify(key, value, digest))
}

func TestComputeDigestIsDeterministic(t *testing.T) {
	key := []byte("master-key")
	value := canary.Value("some-canary-value")

	first := canary.ComputeDigest(key, value)
	second := canary.ComputeDigest(key, value)
	require.Equal(t, first, second)
	require.NotEmpty(t, first)
}

func TestComputeDigestNeverEqualsThePlaintextValue(t *testing.T) {
	key := []byte("master-key")
	value := canary.Value("some-canary-value")

	digest := canary.ComputeDigest(key, value)
	require.NotEqual(t, string(value), string(digest))
}

func TestComputeDigestDependsOnBothKeyAndValue(t *testing.T) {
	value := canary.Value("some-canary-value")

	digestA := canary.ComputeDigest([]byte("key-a"), value)
	digestB := canary.ComputeDigest([]byte("key-b"), value)
	require.NotEqual(t, digestA, digestB, "digest must depend on the master key")

	otherValue := canary.Value("a-different-value")
	digestC := canary.ComputeDigest([]byte("key-a"), otherValue)
	require.NotEqual(t, digestA, digestC, "digest must depend on the value")
}

func TestVerifyAcceptsTheMatchingValueAndRejectsEverythingElse(t *testing.T) {
	key := []byte("master-key")
	value := canary.Value("correct-value")
	digest := canary.ComputeDigest(key, value)

	require.True(t, canary.Verify(key, value, digest))
	require.False(t, canary.Verify(key, canary.Value("wrong-value"), digest))
	require.False(t, canary.Verify([]byte("other-key"), value, digest))
	require.False(t, canary.Verify(key, value, canary.Digest("not-a-real-digest")))
}

func TestIdentifyFindsTheOwningAssignmentAmongManyCandidates(t *testing.T) {
	key := []byte("master-key")

	teamAValue := canary.Value("team-a-value")
	teamBValue := canary.Value("team-b-value")
	teamCValue := canary.Value("team-c-value")

	candidates := []canary.Candidate{
		{AssignmentID: "assignment-a", FlagName: "flag-a", Digest: canary.ComputeDigest(key, teamAValue)},
		{AssignmentID: "assignment-b", FlagName: "flag-b", Digest: canary.ComputeDigest(key, teamBValue)},
		{AssignmentID: "assignment-c", FlagName: "flag-c", Digest: canary.ComputeDigest(key, teamCValue)},
	}

	assignmentID, flagName, ok := canary.Identify(key, teamBValue, candidates)
	require.True(t, ok)
	require.Equal(t, "assignment-b", assignmentID)
	require.Equal(t, "flag-b", flagName)
}

func TestIdentifyReportsNoMatchForAnUnknownValue(t *testing.T) {
	key := []byte("master-key")
	candidates := []canary.Candidate{
		{AssignmentID: "assignment-a", FlagName: "flag-a", Digest: canary.ComputeDigest(key, canary.Value("team-a-value"))},
	}

	_, _, ok := canary.Identify(key, canary.Value("never-issued"), candidates)
	require.False(t, ok)
}

func TestIdentifyReportsNoMatchAgainstAnEmptyCandidateSet(t *testing.T) {
	_, _, ok := canary.Identify([]byte("master-key"), canary.Value("whatever"), nil)
	require.False(t, ok)
}

// TestIdentifyDetectsCrossTeamSubmission is the anti-flag-sharing scenario
// from the doc: team A submits team B's real value. verify-flag must not just
// say "valid" — it must say which assignment the value actually belongs to,
// so the scoring platform can see the mismatch against who submitted it.
func TestIdentifyDetectsCrossTeamSubmission(t *testing.T) {
	key := []byte("master-key")
	teamAValue := canary.Value("team-a-value")
	teamBValue := canary.Value("team-b-value")

	candidates := []canary.Candidate{
		{AssignmentID: "assignment-a", FlagName: "flag-a", Digest: canary.ComputeDigest(key, teamAValue)},
		{AssignmentID: "assignment-b", FlagName: "flag-b", Digest: canary.ComputeDigest(key, teamBValue)},
	}

	// Team A's submitted value is actually team B's canary.
	assignmentID, _, ok := canary.Identify(key, teamBValue, candidates)
	require.True(t, ok)
	require.Equal(t, "assignment-b", assignmentID, "the submitted value must resolve to its true owner, not the submitter")
}

func TestGenerationDerivationIsStableAndUnambiguous(t *testing.T) {
	key := []byte("generation-test-key")
	first := canary.DeriveValue(key, "assignment", 0, "flag")
	require.Equal(t, first, canary.DeriveValue(key, "assignment", 0, "flag"))
	require.NotEqual(t, first, canary.DeriveValue(key, "assignment", 1, "flag"))
	require.NotEqual(t, first, canary.DeriveValue(key, "other", 0, "flag"))
	require.NotEqual(t, first, canary.DeriveValue(key, "assignment", 0, "other"))
	require.NotEqual(t, canary.DeriveValue(key, "a:b", 1, "c"), canary.DeriveValue(key, "a", 1, "b:c"))
}
