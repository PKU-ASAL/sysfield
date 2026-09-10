// Package canary generates per-assignment secret values and verifies
// submissions against their stored digests. It imports the standard library
// only.
//
// Key management, storage and rotation are deliberately not here: the master
// key is a []byte the caller supplies on every call. Core's job is limited to
// generation, digesting and constant-time comparison — the three operations
// that must never leak a timing signal or fall back to something weaker than
// crypto/rand.
package canary

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// valueByteLength is 256 bits of entropy before hex encoding, matching the
// unguessability crypto/rand is meant to provide.
const valueByteLength = 32

// Value is the plaintext canary value injected into one assignment's
// environment through sysbox's sensitive input channel. It must never reach
// storage — only its digest does.
type Value string

// Digest is what gets stored: HMAC-SHA256(masterKey, value), hex-encoded.
// The plaintext value cannot be recovered from it.
type Digest string

// ErrRandomSourceFailed reports that crypto/rand could not supply entropy.
// GenerateValue fails loudly rather than falling back to a weaker source,
// because a canary generated from a predictable source is worthless.
var ErrRandomSourceFailed = errors.New("canary: crypto/rand failed")

// GenerateValue returns a fresh, unguessable value suitable for one
// (team, scenario) pair. Which pair it belongs to is the caller's bookkeeping
// (the canaries table keys on assignment_id); this function only has to make
// the value itself impossible to predict.
func GenerateValue() (Value, error) {
	buf := make([]byte, valueByteLength)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("%w: %v", ErrRandomSourceFailed, err)
	}
	return Value(hex.EncodeToString(buf)), nil
}

// DeriveValue deterministically derives one flag's canary value for one
// assignment from the master key, the assignment id, and the flag name. It is
// the generation strategy for the campaign path, and the reason is a lifecycle
// one: the reconciler needs the plaintext again at apply time to fill sysbox's
// sensitive inputs, but the plaintext must never be stored. A random value
// (GenerateValue) cannot be reproduced, so it would have to be persisted; a
// derived value is reproduced from (masterKey, assignmentID, flagName) and
// therefore never needs to be stored. The flag name keeps each flag of a
// multi-flag scenario a distinct value.
//
// Unpredictability still rests on the master key's secrecy: without it, an
// HMAC output is indistinguishable from random, so a derived canary is exactly
// as unguessable as a random one to anyone who does not hold the key.
func DeriveValue(masterKey []byte, assignmentID, flagName string) Value {
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte("canary:" + assignmentID + ":" + flagName))
	return Value(hex.EncodeToString(mac.Sum(nil)))
}

// ComputeDigest returns HMAC-SHA256(masterKey, value), hex-encoded. Storage
// keeps only this; the plaintext value exists only in the apply request body
// and during the run, per the doc's canary contract.
func ComputeDigest(masterKey []byte, value Value) Digest {
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte(value))
	return Digest(hex.EncodeToString(mac.Sum(nil)))
}

// Verify reports whether submitted hashes to digest under masterKey. It uses
// hmac.Equal rather than ==, so that a wrong guess close to the real value
// does not compare faster or slower than one far from it — a timing
// side-channel on flag verification is a real attack in a competition.
func Verify(masterKey []byte, submitted Value, digest Digest) bool {
	computed := ComputeDigest(masterKey, submitted)
	return hmac.Equal([]byte(computed), []byte(digest))
}

// Candidate pairs an assignment's one stored flag with its digest, for a
// caller that must determine which assignment (if any) a submitted value
// belongs to. FlagName is the canaries-table key the value was derived under,
// so a multi-flag scenario's flags stay distinguishable.
type Candidate struct {
	AssignmentID string
	FlagName     string
	Digest       Digest
}

// Identify scans candidates for the one whose digest matches submitted, and
// is the core of verify-flag's anti-flag-sharing behavior: it answers *which*
// assignment and *which flag* a value belongs to, not just whether it is
// valid. A team submitting another team's real value is not merely "valid" —
// it resolves to that other team's assignment and flag, which the caller can
// then compare against who actually submitted it.
//
// submitted's digest is computed once, then compared against every
// candidate with hmac.Equal, so no single comparison leaks a timing signal
// about how close a guess was.
func Identify(masterKey []byte, submitted Value, candidates []Candidate) (assignmentID, flagName string, ok bool) {
	computed := ComputeDigest(masterKey, submitted)
	for _, candidate := range candidates {
		if hmac.Equal([]byte(computed), []byte(candidate.Digest)) {
			return candidate.AssignmentID, candidate.FlagName, true
		}
	}
	return "", "", false
}
