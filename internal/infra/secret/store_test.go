package secret

import (
	"bytes"
	"context"
	"encoding/base64"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func testKey() []byte { return bytes.Repeat([]byte{7}, 32) }
func TestLocalStoreAESGCMRoundTripAndFreshNonce(t *testing.T) {
	store, err := NewLocalStore(t.TempDir(), testKey())
	require.NoError(t, err)
	ctx := context.Background()
	a, err := store.Put(ctx, "sandbox/1/key", []byte("plaintext"))
	require.NoError(t, err)
	b, err := store.Put(ctx, "sandbox/1/key", []byte("plaintext"))
	require.NoError(t, err)
	require.NotEqual(t, a, b)
	got, err := store.Get(ctx, "sandbox/1/key", b)
	require.NoError(t, err)
	require.Equal(t, []byte("plaintext"), got)
}
func TestLocalStoreRejectsWrongAADKeyAndTamper(t *testing.T) {
	root := t.TempDir()
	store, _ := NewLocalStore(root, testKey())
	ref, err := store.Put(context.Background(), "sandbox/1/key", []byte("secret"))
	require.NoError(t, err)
	_, err = store.Get(context.Background(), "sandbox/2/key", ref)
	require.Error(t, err)
	wrong, _ := NewLocalStore(root, bytes.Repeat([]byte{8}, 32))
	_, err = wrong.Get(context.Background(), "sandbox/1/key", ref)
	require.Error(t, err)
	raw, err := os.ReadFile(filepath.Join(root, ref))
	require.NoError(t, err)
	raw[len(raw)-1] ^= 1
	require.NoError(t, os.WriteFile(filepath.Join(root, ref), raw, 0600))
	_, err = store.Get(context.Background(), "sandbox/1/key", ref)
	require.Error(t, err)
}
func TestLocalStorePermissionsDeleteAndReferenceValidation(t *testing.T) {
	root := t.TempDir()
	store, _ := NewLocalStore(root, testKey())
	ref, err := store.Put(context.Background(), "sandbox/1/key", []byte("secret"))
	require.NoError(t, err)
	dirInfo, _ := os.Stat(root)
	fileInfo, _ := os.Stat(filepath.Join(root, ref))
	require.Equal(t, os.FileMode(0700), dirInfo.Mode().Perm())
	require.Equal(t, os.FileMode(0600), fileInfo.Mode().Perm())
	disk, err := os.ReadFile(filepath.Join(root, ref))
	require.NoError(t, err)
	require.NotContains(t, string(disk), "secret")
	require.NoError(t, store.Delete(context.Background(), ref))
	require.NoError(t, store.Delete(context.Background(), ref))
	_, err = store.Get(context.Background(), "x", "../secret")
	require.Error(t, err)
}
func TestNewLocalStoreRejectsInvalidMasterKey(t *testing.T) {
	_, err := NewLocalStore(t.TempDir(), []byte("short"))
	require.Error(t, err)
	_, err = DecodeMasterKey(base64.StdEncoding.EncodeToString(testKey()))
	require.NoError(t, err)
}
