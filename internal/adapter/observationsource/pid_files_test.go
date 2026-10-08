package observationsource

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPIDDescriptorReadsFreshContentsWithoutReopening(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cgroup")
	require.NoError(t, os.WriteFile(file, []byte("old"), 0600))
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	key := pidFileKey{"exec", 42, 99}
	first, e := r.readPIDCgroup(key, file)
	require.NoError(t, e)
	require.Equal(t, "old", string(first))
	fd := r.pidFiles[key].file
	require.NoError(t, os.WriteFile(file, []byte("new"), 0600))
	second, e := r.readPIDCgroup(key, file)
	require.NoError(t, e)
	require.Equal(t, "new", string(second))
	require.Same(t, fd, r.pidFiles[key].file)
	_, e = r.readPIDCgroup(pidFileKey{"new-exec", 42, 99}, file)
	require.NoError(t, e)
	require.Len(t, r.pidFiles, 2)
	r.closeFiles()
	_, e = fd.Stat()
	require.Error(t, e)
}
func TestPIDDescriptorExpiryEvictsAndMissingExecIsNotCached(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cgroup")
	require.NoError(t, os.WriteFile(file, []byte("ok"), 0600))
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	key := pidFileKey{"exec", 42, 99}
	_, e := r.readPIDCgroup(key, file)
	require.NoError(t, e)
	old := r.pidFiles[key]
	old.expires = time.Now().Add(-time.Second)
	r.pidFiles[key] = old
	_, e = r.readPIDCgroup(key, file)
	require.NoError(t, e)
	_, e = old.file.Stat()
	require.Error(t, e)
	_, e = r.readPIDCgroup(pidFileKey{"", 42, 99}, file)
	require.NoError(t, e)
	require.Len(t, r.pidFiles, 1)
}

func TestPIDDescriptorLimitAndErrorsCloseHandles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cgroup")
	require.NoError(t, os.WriteFile(file, []byte("ok"), 0600))
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	for i := 0; i < pidFileLimit+1; i++ {
		_, e := r.readPIDCgroup(pidFileKey{fmt.Sprint(i), int64(i), 99}, file)
		require.NoError(t, e)
	}
	require.Len(t, r.pidFiles, pidFileLimit)
	key := pidFileKey{"error", 42, 99}
	_, e := r.readPIDCgroup(key, file)
	require.NoError(t, e)
	require.NoError(t, r.pidFiles[key].file.Close())
	_, e = r.readPIDCgroup(key, file)
	require.Error(t, e)
	_, ok := r.pidFiles[key]
	require.False(t, ok)
}

func TestOversizedExecIdentityIsNeverCachedAndReadBudgetRemains(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cgroup")
	require.NoError(t, os.WriteFile(file, []byte("ok"), 0600))
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	_, e := r.readPIDCgroup(pidFileKey{strings.Repeat("x", 513), 42, 99}, file)
	require.NoError(t, e)
	require.Empty(t, r.pidFiles)
	require.NoError(t, os.WriteFile(file, make([]byte, 65537), 0600))
	_, e = r.readPIDCgroup(pidFileKey{"exec", 42, 99}, file)
	require.ErrorContains(t, e, "exceeds budget")
	require.Empty(t, r.pidFiles)
}
