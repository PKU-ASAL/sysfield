package main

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
	require.NoError(t, r.append("cf-test", "first"))
	require.NoError(t, r.append("cf-test", "second"))
	files, err := filepath.Glob(filepath.Join(r.base, "observations", "cf-test", "*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 2)
	var all string
	for _, file := range files {
		b, err := os.ReadFile(file)
		require.NoError(t, err)
		all += string(b)
	}
	require.Contains(t, all, "first\n")
	require.Contains(t, all, "second\n")
}

func TestObservationWriterCountIsBounded(t *testing.T) {
	r := newRouter(t.TempDir())
	r.maxOpenFiles = 2
	defer r.closeFiles()
	for _, topology := range []string{"cf-a", "cf-b", "cf-c", "cf-a"} {
		require.NoError(t, r.append(topology, "event"))
	}
	require.LessOrEqual(t, len(r.files), 2)
	b, err := os.ReadFile(filepath.Join(r.base, "observations", "cf-a", "events.jsonl"))
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(b), "event\n"))
}

func TestObservationPathCannotEscapeRoot(t *testing.T) {
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	require.Error(t, r.append("../../outside", "event"))
}
