package artifact

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestLocalStorePutOpenIsContentAddressedAndRestricted(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(root)
	desc, err := store.Put(context.Background(), bytes.NewReader([]byte("bundle")))
	require.NoError(t, err)
	require.Equal(t, "sha256:"+desc.Digest, desc.Ref)
	r, err := store.Open(context.Background(), desc)
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, []byte("bundle"), got)
	info, err := os.Stat(root)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0700), info.Mode().Perm())
}

func TestLocalStoreOpenRejectsInvalidReference(t *testing.T) {
	store := NewLocalStore(t.TempDir())
	_, err := store.Open(context.Background(), Descriptor{Digest: "abc", Ref: "../../secret"})
	require.Error(t, err)
}

func TestLocalStoreRejectsOversizeAndCorruption(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(root)
	_, err := store.Put(context.Background(), io.LimitReader(zeroReader{}, maxArchiveSize+1))
	require.ErrorContains(t, err, "size")
	desc, err := store.Put(context.Background(), bytes.NewReader([]byte("bundle")))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, desc.Digest+".tar.gz"), []byte("changed"), 0600))
	_, err = store.Open(context.Background(), desc)
	require.ErrorContains(t, err, "integrity")
}

func TestLocalStoreOpenValidatesAndReturnsSameFileDescriptor(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(root)
	desc, err := store.Put(context.Background(), bytes.NewReader([]byte("bundle")))
	require.NoError(t, err)
	original := openArtifactFile
	t.Cleanup(func() { openArtifactFile = original })
	calls := 0
	openArtifactFile = func(name string) (*os.File, error) { calls++; return os.Open(name) }
	r, err := store.Open(context.Background(), desc)
	require.NoError(t, err)
	defer r.Close()
	require.Equal(t, 1, calls)
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, []byte("bundle"), got)
}
