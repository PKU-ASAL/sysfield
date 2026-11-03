package observationarchive

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSealRetiredSkipsActiveAndRecoversAfterRestart(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1, 1)
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	if err := w.Append("cf-a", `{}`); err != nil {
		t.Fatal(err)
	}
	if err := w.SealRetired(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "observations", "cf-a")
	if _, err := os.Stat(filepath.Join(dir, sealName(1))); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, sealName(2))); !os.IsNotExist(err) {
		t.Fatal("active segment sealed")
	}
	w.Close()
	restarted := NewWriter(base, 1, 1)
	defer restarted.Close()
	if err := restarted.SealRetired(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, sealName(2))); err != nil {
		t.Fatal(err)
	}
}
