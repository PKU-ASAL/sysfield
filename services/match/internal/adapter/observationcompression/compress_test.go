package observationcompression

import (
	"bytes"
	"context"
	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func fixture(t *testing.T) (*os.Root, string, archive.SealedSegment, []byte) {
	t.Helper()
	base := t.TempDir()
	w := archive.NewWriter(base, 8<<20, 1)
	defer w.Close()
	for i := 0; i < 3; i++ {
		if err := w.Append("cf-a", `{"event":"`+strings.Repeat("abc", 400000)+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	seal, err := w.Seal("cf-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "observations", "cf-a")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	raw, err := os.ReadFile(filepath.Join(dir, seal.File))
	if err != nil {
		t.Fatal(err)
	}
	return root, t.TempDir(), seal, raw
}
func TestCompressSealedRoundTripAndRandomReads(t *testing.T) {
	source, out, seal, want := fixture(t)
	rep, err := CompressSealedSegment(t.Context(), source, out, seal)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Frames) < 3 {
		t.Fatal("expected independent frames")
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r, err := Open(t.Context(), root, seal)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(io.NewSectionReader(r, 0, seal.Bytes))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("logical bytes changed", err)
	}
	var wg sync.WaitGroup
	for _, offset := range []int64{0, blockBytes - 3, 2*blockBytes - 7, seal.Bytes - 12} {
		wg.Add(1)
		go func(offset int64) {
			defer wg.Done()
			buf := make([]byte, 32)
			n, e := r.ReadAt(buf, offset)
			count := min(32, len(want)-int(offset))
			if n != count || !bytes.Equal(buf[:n], want[offset:offset+int64(n)]) || (e != nil && e != io.EOF) {
				t.Error("random read mismatch", offset, n, e)
			}
		}(offset)
	}
	wg.Wait()
	again, err := CompressSealedSegment(t.Context(), source, out, seal)
	if err != nil || again.File != rep.File {
		t.Fatal("retry", err)
	}
	if err = os.Truncate(filepath.Join(out, rep.File), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(t.Context(), root, seal); err == nil {
		t.Fatal("truncation accepted")
	}
}
func TestCompressionCancellationAndUntrustedSealPreserveSource(t *testing.T) {
	source, out, seal, want := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CompressSealedSegment(ctx, source, out, seal); err == nil {
		t.Fatal("cancellation ignored")
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatal("cancelled output published")
	}
	changed := seal
	changed.Events++
	if _, err := CompressSealedSegment(t.Context(), source, out, changed); err == nil {
		t.Fatal("untrusted seal accepted")
	}
	f, _ := source.Open(seal.File)
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, want) {
		t.Fatal("source modified")
	}
}

func TestExtentCheckDoesNotDecodeButOpenVerifiesContent(t *testing.T) {
	source, out, seal, _ := fixture(t)
	rep, err := CompressSealedSegment(t.Context(), source, out, seal)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := os.OpenFile(filepath.Join(out, rep.File), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{0, 0, 0, 0}, 0)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A continuation extent check must not repeatedly decode consumed segments.
	if err = Check(root, seal); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(t.Context(), root, seal); err == nil {
		t.Fatal("actual read accepted corrupt frame")
	}
}
