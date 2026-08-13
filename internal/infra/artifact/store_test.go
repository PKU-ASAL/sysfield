package artifact

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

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
