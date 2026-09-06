package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// identity is the data plane's persistent X25519 keypair. The private key is
// the same 32 bytes on the X25519 curve WireGuard uses, encoded as 64 hex
// chars for the UAPI "private_key=" line and for CYBERFIELD_WG_PRIVATE_KEY; the
// public key is the same 32 bytes as base64 (44 chars), the exact encoding
// WireGuard shows in its own keys and the one the control plane hands to peers.
type identity struct {
	privateKeyHex string // 64 hex chars
	publicKeyB64  string // 44 chars, WireGuard base64
}

// loadIdentity returns the process identity, generating a fresh keypair when
// privateKeyHex is empty. generated reports whether a fresh key was made, so
// the caller can log it for the operator to persist — a data-plane key change
// invalidates every already-issued peer config.
func loadIdentity(privateKeyHex string) (id identity, generated bool, err error) {
	if privateKeyHex != "" {
		id, err = identityFromHex(privateKeyHex)
		return id, false, err
	}
	id, err = generateIdentity()
	return id, true, err
}

func generateIdentity() (identity, error) {
	privateKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return identity{}, fmt.Errorf("generate X25519 key: %w", err)
	}
	return identity{
		privateKeyHex: hex.EncodeToString(privateKey.Bytes()),
		publicKeyB64:  base64.StdEncoding.EncodeToString(privateKey.PublicKey().Bytes()),
	}, nil
}

// identityFromHex reconstructs the identity from a 64-hex-char private key.
// crypto/ecdh's X25519 clamps the scalar exactly the way wireguard-go does, so
// the public key derived here matches what the device derives from the same
// bytes.
func identityFromHex(privateKeyHex string) (identity, error) {
	raw, err := hex.DecodeString(privateKeyHex)
	if err != nil {
		return identity{}, fmt.Errorf("CYBERFIELD_WG_PRIVATE_KEY: not hex: %w", err)
	}
	if len(raw) != 32 {
		return identity{}, fmt.Errorf("CYBERFIELD_WG_PRIVATE_KEY: want 32 bytes (64 hex chars), got %d", len(raw))
	}
	privateKey, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return identity{}, fmt.Errorf("CYBERFIELD_WG_PRIVATE_KEY: %w", err)
	}
	return identity{
		privateKeyHex: hex.EncodeToString(privateKey.Bytes()),
		publicKeyB64:  base64.StdEncoding.EncodeToString(privateKey.PublicKey().Bytes()),
	}, nil
}

// decodePublicKey decodes a peer's WireGuard base64 public key into its raw
// 32 bytes, rejecting anything that is not exactly one X25519 key.
func decodePublicKey(b64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("public_key: not valid base64: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("public_key: want 32 bytes, got %d", len(raw))
	}
	return raw, nil
}
