package observationread

import (
	"bytes"
	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestResolverUsesPublishedRepresentationAndRefusesCorruption(t *testing.T) {
	base, store := t.TempDir(), t.TempDir()
	w := archive.NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{"value":1}`); err != nil {
		t.Fatal(err)
	}
	seal, err := w.Seal("cf-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(base, "observations", "cf-a"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out := filepath.Join(store, "cf-a")
	if err = os.Mkdir(out, 0700); err != nil {
		t.Fatal(err)
	}
	resolver := Resolver{CompressedRoot: store}
	raw, err := resolver.Open(t.Context(), root, "cf-a", seal.Segment)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := io.ReadAll(io.NewSectionReader(raw, 0, seal.Bytes))
	raw.Close()
	rep, err := observationcompression.CompressSealedSegment(t.Context(), root, out, seal)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(base, "observations", "cf-a", seal.File)); err != nil {
		t.Fatal(err)
	}
	compressed, err := resolver.Open(t.Context(), root, "cf-a", seal.Segment)
	if err != nil {
		t.Fatal(err)
	}
	got, e := io.ReadAll(io.NewSectionReader(compressed, 0, seal.Bytes))
	compressed.Close()
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("logical bytes changed", e)
	}
	if err = os.Truncate(filepath.Join(out, rep.File), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = resolver.Open(t.Context(), root, "cf-a", seal.Segment); err == nil {
		t.Fatal("corrupt published representation accepted")
	}
}
