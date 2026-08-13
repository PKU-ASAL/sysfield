package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildBundleIsCanonicalAndContentAddressed(t *testing.T) {
	makeTree := func(root string, reverse bool) {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "initialize"), 0o755))
		files := []struct{ n, c string }{{"scenario.yaml", "version: 1"}, {"topology.hcl", "network {}"}, {"initialize/playbook.yaml", "- hosts: all"}}
		if reverse {
			for i, j := 0, len(files)-1; i < j; i, j = i+1, j-1 {
				files[i], files[j] = files[j], files[i]
			}
		}
		for _, f := range files {
			require.NoError(t, os.WriteFile(filepath.Join(root, f.n), []byte(f.c), 0o644))
			require.NoError(t, os.Chtimes(filepath.Join(root, f.n), time.Unix(123, 0), time.Unix(999, 0)))
		}
	}
	a, b := t.TempDir(), t.TempDir()
	makeTree(a, false)
	makeTree(b, true)
	rawA, descA, err := BuildBundle(a)
	require.NoError(t, err)
	rawB, descB, err := BuildBundle(b)
	require.NoError(t, err)
	require.Equal(t, descA.Digest, descB.Digest)
	require.Equal(t, rawA, rawB)
	require.NoError(t, os.WriteFile(filepath.Join(b, "topology.hcl"), []byte("changed"), 0o644))
	_, changed, err := BuildBundle(b)
	require.NoError(t, err)
	require.NotEqual(t, descA.Digest, changed.Digest)
}

func TestBuildBundleRejectsNonRegularEntries(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte("x"), 0o644))
	require.NoError(t, os.Symlink("topology.hcl", filepath.Join(root, "link")))
	_, _, err := BuildBundle(root)
	require.ErrorContains(t, err, "regular")
}

func TestExtractBundleRejectsUnsafeArchives(t *testing.T) {
	for _, tc := range []struct {
		name     string
		headers  []*tar.Header
		contents [][]byte
	}{{"parent", []*tar.Header{{Name: "../escape", Mode: 0644, Size: 1}}, [][]byte{[]byte("x")}}, {"absolute", []*tar.Header{{Name: "/escape", Mode: 0644, Size: 1}}, [][]byte{[]byte("x")}}, {"symlink", []*tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "x"}}, nil}, {"duplicate", []*tar.Header{{Name: "a", Mode: 0644, Size: 1}, {Name: "./a", Mode: 0644, Size: 1}}, [][]byte{[]byte("x"), []byte("y")}}} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			for i, h := range tc.headers {
				require.NoError(t, tw.WriteHeader(h))
				if i < len(tc.contents) {
					_, _ = tw.Write(tc.contents[i])
				}
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gz.Close())
			require.Error(t, ExtractBundle(bytes.NewReader(buf.Bytes()), t.TempDir()))
		})
	}
}

func TestExtractBundleRejectsLimits(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	h := &tar.Header{Name: "large", Mode: 0644, Size: maxFileSize + 1}
	require.NoError(t, tw.WriteHeader(h))
	_, err := io.CopyN(tw, zeroReader{}, h.Size)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	require.ErrorContains(t, ExtractBundle(bytes.NewReader(buf.Bytes()), t.TempDir()), "size")
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
