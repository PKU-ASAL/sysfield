package workflow

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core"
)

var ErrDigestMismatch = errors.New("digest verification mismatch")

type ValueVerifier struct {
	guest core.GuestExecutor
}

func NewValueVerifier(guest core.GuestExecutor) *ValueVerifier {
	return &ValueVerifier{guest: guest}
}

func (v *ValueVerifier) VerifyEnvironment(ctx context.Context, topology string, definition core.VerificationDefinition, expectedDigest string) error {
	if v == nil || v.guest == nil || topology == "" || definition.Type != "command_digest" || definition.Node == "" || len(definition.Argv) == 0 || definition.Argv[0] == "" {
		return fmt.Errorf("invalid verification request")
	}
	expected, err := decodeDigest(expectedDigest)
	if err != nil {
		return fmt.Errorf("invalid expected digest")
	}
	result, err := v.guest.Exec(ctx, topology, definition.Node, core.GuestExecutionRequest{Argv: append([]string(nil), definition.Argv...)})
	if err != nil {
		return fmt.Errorf("execute digest verification: %w", err)
	}
	if result.Status != core.GuestExecutionCompleted || result.ExitCode != 0 || result.Truncated || len(result.Stderr) != 0 {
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
