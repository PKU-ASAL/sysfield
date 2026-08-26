package initialization

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var ErrDigestMismatch = errors.New("digest verification mismatch")

// VerifyCandidateDigest compares an untrusted candidate with a persisted
// generated-value digest without exposing either the expected digest or any
// information about how close the candidate was. It is shared by guest
// verification and competition submission adapters.
func VerifyCandidateDigest(candidate []byte, expectedDigest string) bool {
	expected, err := decodeDigest(expectedDigest)
	if err != nil {
		return false
	}
	actual := sha256.Sum256(candidate)
	return subtle.ConstantTimeCompare(actual[:], expected) == 1
}

type ValueVerifier struct {
	guest GuestExecutor
}

func NewValueVerifier(guest GuestExecutor) *ValueVerifier {
	return &ValueVerifier{guest: guest}
}

func (v *ValueVerifier) VerifyEnvironment(ctx context.Context, topology string, definition VerificationDefinition, expectedDigest string) error {
	if v == nil || v.guest == nil || topology == "" || definition.Type != "command_digest" || definition.Node == "" || len(definition.Argv) == 0 || definition.Argv[0] == "" {
		return fmt.Errorf("invalid verification request")
	}
	expected, err := decodeDigest(expectedDigest)
	if err != nil {
		return fmt.Errorf("invalid expected digest")
	}
	result, err := v.guest.Exec(ctx, topology, definition.Node, GuestExecutionRequest{Argv: append([]string(nil), definition.Argv...)})
	if err != nil {
		return fmt.Errorf("execute digest verification: %w", err)
	}
	if result.Status != GuestExecutionCompleted || result.ExitCode != 0 || result.Truncated || len(result.Stderr) != 0 {
		return fmt.Errorf("digest verification command failed")
	}
	evidence := strings.TrimSpace(string(result.Stdout))
	if strings.ContainsAny(evidence, "\r\n") {
		return fmt.Errorf("invalid digest evidence")
	}
	fields := strings.Fields(evidence)
	if len(fields) == 0 {
		return fmt.Errorf("invalid digest evidence")
	}
	actual, err := decodeDigest(fields[0])
	if err != nil {
		return fmt.Errorf("invalid digest evidence")
	}
	if subtle.ConstantTimeCompare(expected, actual) != 1 {
		return ErrDigestMismatch
	}
	return nil
}

func decodeDigest(value string) ([]byte, error) {
	if len(value) != 64 {
		return nil, fmt.Errorf("digest must be 64 hex characters")
	}
	return hex.DecodeString(value)
}
