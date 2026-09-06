package main

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGenerateIdentityProducesEncodedKeys(t *testing.T) {
	id, err := generateIdentity()
	require.NoError(t, err)

	priv, err := hex.DecodeString(id.privateKeyHex)
	require.NoError(t, err)
	require.Len(t, priv, 32)

	require.Len(t, id.publicKeyB64, 44)
	pub, err := base64.StdEncoding.DecodeString(id.publicKeyB64)
	require.NoError(t, err)
	require.Len(t, pub, 32)
}

func TestLoadIdentityGeneratesWhenUnset(t *testing.T) {
	id, generated, err := loadIdentity("")
	require.NoError(t, err)
	require.True(t, generated)
	require.Len(t, id.privateKeyHex, 64)
	require.Len(t, id.publicKeyB64, 44)
}

func TestLoadIdentityUsesProvidedKey(t *testing.T) {
	id, generated, err := loadIdentity("")
	require.NoError(t, err)
	require.True(t, generated)

	reloaded, generated, err := loadIdentity(id.privateKeyHex)
	require.NoError(t, err)
	require.False(t, generated)
	require.Equal(t, id.privateKeyHex, reloaded.privateKeyHex)
	require.Equal(t, id.publicKeyB64, reloaded.publicKeyB64)
}

func TestIdentityFromHexRejectsNonHex(t *testing.T) {
	_, err := identityFromHex("zz")
	require.Error(t, err)
}

func TestIdentityFromHexRejectsWrongLength(t *testing.T) {
	_, err := identityFromHex("abcd")
	require.Error(t, err)
}

func TestDecodePublicKey(t *testing.T) {
	raw := make([]byte, 32)
	raw[0] = 0x01
	b64 := base64.StdEncoding.EncodeToString(raw)

	got, err := decodePublicKey(b64)
	require.NoError(t, err)
	require.Equal(t, raw, got)
}

func TestDecodePublicKeyRejectsShortKey(t *testing.T) {
	_, err := decodePublicKey(base64.StdEncoding.EncodeToString([]byte("short")))
	require.Error(t, err)
}

func TestDecodePublicKeyRejectsInvalidBase64(t *testing.T) {
	_, err := decodePublicKey("not*base64!!")
	require.Error(t, err)
}
