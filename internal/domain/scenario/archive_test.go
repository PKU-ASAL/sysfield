package scenario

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

func TestBuildBundleRejectsHardlinks(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "a")
	require.NoError(t, os.WriteFile(first, []byte("x"), 0644))
	require.NoError(t, os.Link(first, filepath.Join(root, "b")))
	_, _, err := BuildBundle(root)
	require.ErrorContains(t, err, "hardlink")
}

func TestBuildBundleSkipsRuntimeImageDirectory(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "images"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "images", "rootfs.ext4"), []byte("image"), 0o644))
	raw, _, err := BuildBundle(root)
	require.NoError(t, err)
	dest := filepath.Join(t.TempDir(), "extracted")
	require.NoError(t, ExtractBundle(bytes.NewReader(raw), dest))
	require.FileExists(t, filepath.Join(dest, "topology.hcl"))
	_, err = os.Stat(filepath.Join(dest, "images"))
	require.True(t, os.IsNotExist(err), "runtime image assets must not be bundled")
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
			require.Error(t, ExtractBundle(bytes.NewReader(buf.Bytes()), filepath.Join(t.TempDir(), "out")))
		})
	}
}

func TestExtractBundleRequiresAbsentDestinationAndCleansFailure(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "bundle")
	require.NoError(t, os.Mkdir(dest, 0700))
	require.ErrorContains(t, ExtractBundle(bytes.NewReader(nil), dest), "exist")
	require.NoError(t, os.Remove(dest))
	require.Error(t, ExtractBundle(bytes.NewReader([]byte("invalid")), dest))
	_, err := os.Stat(dest)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestExtractBundleRejectsNonCanonicalPath(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "dir/../file", Mode: 0644, Size: 1}))
	_, _ = tw.Write([]byte("x"))
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	require.ErrorContains(t, ExtractBundle(bytes.NewReader(buf.Bytes()), filepath.Join(t.TempDir(), "out")), "canonical")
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
	require.ErrorContains(t, ExtractBundle(bytes.NewReader(buf.Bytes()), filepath.Join(t.TempDir(), "out")), "size")
}

func TestExtractBundleSyncsFileAndDirectories(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(src, "file"), []byte("x"), 0644))
	raw, _, err := BuildBundle(src)
	require.NoError(t, err)
	original := syncArtifactPath
	t.Cleanup(func() { syncArtifactPath = original })
	var synced []string
	syncArtifactPath = func(name string) error { synced = append(synced, name); return nil }
	dest := filepath.Join(root, "out")
	require.NoError(t, ExtractBundle(bytes.NewReader(raw), dest))
	require.GreaterOrEqual(t, len(synced), 2)
	require.Equal(t, filepath.Dir(dest), synced[len(synced)-1])
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
