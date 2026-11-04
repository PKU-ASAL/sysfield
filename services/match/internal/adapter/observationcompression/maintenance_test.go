package observationcompression

import (
	"context"
	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"os"
	"path/filepath"
	"testing"
)

func TestMaintenanceDiscoveryCompressionAndReplay(t *testing.T) {
	base, out := t.TempDir(), t.TempDir()
	w := archive.NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{"n":1}`); err != nil {
		t.Fatal(err)
	}
	m, err := OpenMaintenance(base, out, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if another, e := OpenMaintenance(base, out, 64<<20); e == nil {
		another.Close()
		t.Fatal("second writer accepted")
	}
	found := []obs.Segment{}
	register := func(s obs.Segment, _ bool) error { found = append(found, s); return nil }
	if err = m.Discover(t.Context(), register); err != nil || len(found) != 0 {
		t.Fatal("unsealed segment discovered", err)
	}
	if _, err = w.Seal("cf-a", 1); err != nil {
		t.Fatal(err)
	}
	if err = m.Discover(t.Context(), register); err != nil || len(found) != 1 {
		t.Fatal("seal not discovered", err)
	}
	task := obs.MaintenanceTask{Topology: "cf-a", Sequence: 1, Operation: "compress"}
	m.quota = 1
	if _, err = m.Compress(t.Context(), task); err == nil {
		t.Fatal("staging quota ignored")
	}
	m.quota = 64 << 20
	first, err := m.Compress(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Compress(t.Context(), task)
	if err != nil || first != second {
		t.Fatal("published object retry failed", err)
	}
	raw, err := os.ReadFile(filepath.Join(base, "observations", "cf-a", found[0].SourceFile))
	if err != nil || len(raw) == 0 {
		t.Fatal("source removed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = m.Discover(ctx, register); err == nil {
		t.Fatal("cancelled scan ignored")
	}
}

func TestDiscoveryContinuesPastCorruptSegmentAndResumes(t *testing.T) {
	base, out := t.TempDir(), t.TempDir()
	w := archive.NewWriter(base, 1, 1)
	defer w.Close()
	for i := 0; i < 3; i++ {
		if err := w.Append("cf-a", `{}`); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Seal("cf-a", uint64(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	// Corrupt only the earliest source; later committed evidence remains useful.
	if err := os.WriteFile(filepath.Join(base, "observations", "cf-a", "events-00000000000000000001.jsonl"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := OpenMaintenance(base, out, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(t.Context())
	seen := []uint64{}
	err = m.Discover(ctx, func(seg obs.Segment, _ bool) error { seen = append(seen, seg.Sequence); cancel(); return nil })
	if err == nil || len(seen) != 1 || seen[0] != 2 {
		t.Fatal("scan did not isolate corrupt segment", seen, err)
	}
	seen = nil
	if err = m.Discover(t.Context(), func(seg obs.Segment, _ bool) error { seen = append(seen, seg.Sequence); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != 3 {
		t.Fatal("scan restarted instead of resuming", seen)
	}
}

func TestRestartRecoversOnlyOwnedTemporaryFiles(t *testing.T) {
	base, out := t.TempDir(), t.TempDir()
	w := archive.NewWriter(base, 1024, 1)
	defer w.Close()
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Seal("cf-a", 1); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, "cf-a")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	temp, err := os.CreateTemp(dir, ".compress-")
	if err != nil {
		t.Fatal(err)
	}
	name := temp.Name()
	if err = temp.Truncate(49 << 20); err != nil {
		t.Fatal(err)
	}
	temp.Close()
	unknown := filepath.Join(dir, "operator-note")
	if err = os.WriteFile(unknown, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := OpenMaintenance(base, out, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = m.Compress(t.Context(), obs.MaintenanceTask{Topology: "cf-a", Sequence: 1, Operation: "compress"}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("orphan staging remains", err)
	}
	if _, err = os.Stat(unknown); err != nil {
		t.Fatal("unknown file removed", err)
	}
	if _, err = os.Stat(filepath.Join(base, "observations", "cf-a", "events-00000000000000000001.jsonl")); err != nil {
		t.Fatal("canonical removed", err)
	}
}
