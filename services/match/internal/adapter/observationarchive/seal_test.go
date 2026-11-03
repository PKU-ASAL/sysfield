package observationarchive

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSealIsImmutableAndAppendRotates(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{"type":"first"}`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "observations", "cf-a")
	before, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	seal, err := w.Seal("cf-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.Seal("cf-a", 1)
	if err != nil || again != seal {
		t.Fatalf("duplicate: %+v %v", again, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("seal rewrote manifest")
	}
	if seal.Events != 1 || len(seal.SHA256) != 64 {
		t.Fatal(seal)
	}
	if err = w.Append("cf-a", `{"type":"next"}`); err != nil {
		t.Fatal(err)
	}
	m, err := Load(base, "cf-a")
	if err != nil || len(m.Segments) != 2 {
		t.Fatalf("manifest %+v %v", m, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r, err := OpenLogicalSegment(root, "cf-a", m.Segments[0])
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(io.NewSectionReader(r, 0, m.Segments[0].Bytes))
	if err != nil || !bytes.Contains(data, []byte("first")) {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, m.Segments[0].File), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenLogicalSegment(root, "cf-a", m.Segments[0]); err == nil {
		t.Fatal("corruption accepted")
	}
}

func TestSealPublicationFailureRetainsSource(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	w.syncFile = func(f *os.File) error {
		if strings.HasPrefix(filepath.Base(f.Name()), ".seal-") {
			return errors.New("sync failed")
		}
		return f.Sync()
	}
	if _, err := w.Seal("cf-a", 1); err == nil {
		t.Fatal("failed seal succeeded")
	}
	dir := filepath.Join(base, "observations", "cf-a")
	if _, err := os.Stat(filepath.Join(dir, sealName(1))); !os.IsNotExist(err) {
		t.Fatal("failed seal published")
	}
	m, err := Load(base, "cf-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Read(base, "cf-a", m.Segments[0], 0, 1024); err != nil {
		t.Fatal(err)
	}
	w.syncFile = (*os.File).Sync
	if _, err = w.Seal("cf-a", 1); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentSealsAndAppend(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Seal("cf-a", 1); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.Seal("cf-a", 1); err != nil {
				t.Error(err)
			}
		}()
	}
	if err := w.Append("cf-a", `{"next":true}`); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	m, err := Load(base, "cf-a")
	if err != nil || len(m.Segments) != 2 {
		t.Fatal(m, err)
	}
}
func TestLogicalReaderBoundsAndSameSizeCorruption(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{"test":1}`); err != nil {
		t.Fatal(err)
	}
	m, _ := Load(base, "cf-a")
	s := m.Segments[0]
	if _, err := w.Seal("cf-a", 1); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "observations", "cf-a")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	prefix := s
	prefix.Bytes = 5
	reader, err := OpenLogicalSegment(root, "cf-a", prefix)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 10)
	n, err := reader.ReadAt(buf, 0)
	reader.Close()
	if n != 5 || err != io.EOF {
		t.Fatal(n, err)
	}
	path := filepath.Join(dir, s.File)
	raw, _ := os.ReadFile(path)
	raw[0] = '['
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenLogicalSegment(root, "cf-a", s); err == nil {
		t.Fatal("same-size corruption accepted")
	}
}

type sealingDirectory struct {
	SegmentDirectory
	seal func()
}

func (d sealingDirectory) Lstat(name string) (os.FileInfo, error) {
	if strings.HasPrefix(name, "seal-") {
		d.seal()
	}
	return d.SegmentDirectory.Lstat(name)
}
func TestLogicalReadDuringConcurrentSealKeepsOldPrefix(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 4096, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	m, _ := Load(base, "cf-a")
	root, err := os.OpenRoot(filepath.Join(base, "observations", "cf-a"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dir := sealingDirectory{SegmentDirectory: root, seal: func() {
		if err := w.Append("cf-a", `{"later":true}`); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Seal("cf-a", 1); err != nil {
			t.Fatal(err)
		}
	}}
	r, err := OpenLogicalSegment(dir, "cf-a", m.Segments[0])
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	raw, err := io.ReadAll(io.NewSectionReader(r, 0, m.Segments[0].Bytes+1000))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(raw)) != m.Segments[0].Bytes || bytes.Contains(raw, []byte("later")) {
		t.Fatal("snapshot widened")
	}
}
