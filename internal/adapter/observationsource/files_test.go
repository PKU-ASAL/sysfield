package observationsource

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObservationRotationPreservesAllEventsByDefault(t *testing.T) {
	r := newRouter(t.TempDir())
	r.maxBytes = 8
	defer r.closeFiles()
	require.NoError(t, r.append("cf-test", `{"value":"first"}`))
	require.NoError(t, r.append("cf-test", `{"value":"second"}`))
	files, err := filepath.Glob(filepath.Join(r.base, "observations", "cf-test", "*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 2)
	var all string
	for _, file := range files {
		b, err := os.ReadFile(file)
		require.NoError(t, err)
		all += string(b)
	}
	require.Contains(t, all, `"value":"first"`)
	require.Contains(t, all, `"value":"second"`)
}

func TestObservationWriterCountIsBounded(t *testing.T) {
	r := newRouter(t.TempDir())
	r.maxOpenFiles = 2
	defer r.closeFiles()
	for _, topology := range []string{"cf-a", "cf-b", "cf-c", "cf-a"} {
		require.NoError(t, r.append(topology, `{"value":"event"}`))
	}
	require.NotNil(t, r.archive)
	b, err := readSegments(r.base, "cf-a")
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(b), `"value":"event"`))
}

func TestObservationPathCannotEscapeRoot(t *testing.T) {
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	require.Error(t, r.append("../../outside", `{"value":"event"}`))
}

func readSegments(base, topology string) ([]byte, error) {
	paths, err := filepath.Glob(filepath.Join(base, "observations", topology, "events*.jsonl"))
	if err != nil {
		return nil, err
	}
	var data []byte
	for _, p := range paths {
		b, e := os.ReadFile(p)
		if e != nil {
			return nil, e
		}
		data = append(data, b...)
	}
	return data, nil
}

func TestArchiveDirectoryCannotBeRedirectedThroughSymlink(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(base, "observations"), 0700))
	require.NoError(t, os.Symlink(outside, filepath.Join(base, "observations", "cf-test")))
	r := newRouter(base)
	defer r.closeFiles()
	require.Error(t, r.append("cf-test", `{"value":"event"}`))
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries)
}
