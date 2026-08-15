package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type verificationGuestFake struct {
	result core.GuestExecutionResult
	err    error
	got    core.GuestExecutionRequest
	node   string
}

func (f *verificationGuestFake) Exec(_ context.Context, _, node string, request core.GuestExecutionRequest) (core.GuestExecutionResult, error) {
	f.node, f.got = node, request
	return f.result, f.err
}

func TestValueVerifierAcceptsExactlyOneMatchingDigest(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	guest := &verificationGuestFake{result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte("  " + strings.ToUpper(digest) + "\n")}}
	verifier := NewValueVerifier(guest)
	err := verifier.VerifyEnvironment(context.Background(), "campus-1", core.VerificationDefinition{Key: "proof", Type: "command_digest", Node: "web", Argv: []string{"sha256sum", "/flag"}}, digest)
	require.NoError(t, err)
	require.Equal(t, "web", guest.node)
	require.Equal(t, []string{"sha256sum", "/flag"}, guest.got.Argv)
}

func TestValueVerifierAcceptsStandardSHA256SumOutput(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	guest := &verificationGuestFake{result: core.GuestExecutionResult{
		Status: core.GuestExecutionCompleted,
		Stdout: []byte(digest + "  /srv/www/canary\n"),
	}}

	err := NewValueVerifier(guest).VerifyEnvironment(context.Background(), "campus-1", core.VerificationDefinition{
		Key: "proof", Type: "command_digest", Node: "web", Argv: []string{"sha256sum", "/srv/www/canary"},
	}, digest)

	require.NoError(t, err)
}

func TestValueVerifierRejectsInvalidEvidence(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	tests := []struct {
		name   string
		result core.GuestExecutionResult
		err    error
	}{
		{name: "extra output", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(digest + "\nextra")}},
		{name: "malformed", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(strings.Repeat("z", 64))}},
		{name: "mismatch", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(strings.Repeat("cd", 32))}},
		{name: "stderr", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(digest), Stderr: []byte("warning")}},
		{name: "truncated", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(digest), Truncated: true}},
		{name: "nonzero", result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, ExitCode: 7, Stdout: []byte(digest)}},
		{name: "cancelled", result: core.GuestExecutionResult{Status: core.GuestExecutionCancelled}, err: errors.New("cancelled")},
		{name: "timeout", err: context.DeadlineExceeded},
		{name: "transport", err: errors.New("transport unavailable")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			guest := &verificationGuestFake{result: tc.result, err: tc.err}
			err := NewValueVerifier(guest).VerifyEnvironment(context.Background(), "campus-1", core.VerificationDefinition{Key: "proof", Type: "command_digest", Node: "web", Argv: []string{"digest"}}, digest)
			require.Error(t, err)
		})
	}
}

func TestValueVerifierTypesOnlyValidDigestDifferenceAsMismatch(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	mismatch := &verificationGuestFake{result: core.GuestExecutionResult{Status: core.GuestExecutionCompleted, Stdout: []byte(strings.Repeat("cd", 32))}}
	err := NewValueVerifier(mismatch).VerifyEnvironment(context.Background(), "campus-1", core.VerificationDefinition{Type: "command_digest", Node: "web", Argv: []string{"digest"}}, digest)
	require.ErrorIs(t, err, ErrDigestMismatch)
	transport := &verificationGuestFake{err: errors.New("transport unavailable")}
	err = NewValueVerifier(transport).VerifyEnvironment(context.Background(), "campus-1", core.VerificationDefinition{Type: "command_digest", Node: "web", Argv: []string{"digest"}}, digest)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrDigestMismatch)
}

func TestValueVerifierRejectsInvalidDefinitionOrStoredDigestBeforeGuestCall(t *testing.T) {
	guest := &verificationGuestFake{}
	verifier := NewValueVerifier(guest)
	require.Error(t, verifier.VerifyEnvironment(context.Background(), "", core.VerificationDefinition{}, "bad"))
	require.Empty(t, guest.node)
}
