package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
)

// cursorKeyContext separates this derivation from every other use of the master key.
const cursorKeyContext = "sysfield-gateway-cursor-v1"

// minMasterKeyBytes is the same floor sysfield-match enforces for SYSFIELD_MASTER_KEY.
const minMasterKeyBytes = 32

// deriveCursorKey returns the key that signs export and page cursors.
//
// A cursor is stored by consumers (the detection service keeps a resume cursor per environment) and
// must keep verifying after the gateway restarts, so the key cannot be random per process: a random
// key made every restart invalidate every stored cursor. Deriving it from the deployment's master key
// keeps it identical across restarts and replicas without a new secret to distribute. Rotating the
// master key expires the in-flight cursors, and nothing else does.
func deriveCursorKey(master []byte) ([]byte, error) {
	if len(master) < minMasterKeyBytes {
		return nil, fmt.Errorf("SYSFIELD_MASTER_KEY must be at least %d bytes (generate with `openssl rand -hex 32`); got %d", minMasterKeyBytes, len(master))
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(cursorKeyContext))
	return mac.Sum(nil), nil
}
