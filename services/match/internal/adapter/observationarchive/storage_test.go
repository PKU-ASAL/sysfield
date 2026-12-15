package observationarchive

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDedicatedMountValidation(t *testing.T) {
	valid := "1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 8:2 / /archive rw - ext4 /dev/archive rw\n"
	for _, tc := range []struct {
		name, info, device string
		want               bool
	}{
		{"dedicated", valid, "8:2", true},
		{"missing", "1 0 8:1 / / rw - ext4 /dev/root rw\n", "8:1", false},
		{"system disk", "1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 8:1 /other /archive rw - ext4 /dev/root rw\n", "8:1", false},
		{"wrong device", valid, "8:3", false},
		{"readonly", "1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 8:2 / /archive ro - ext4 /dev/archive ro\n", "8:2", false},
		{"memory", "1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 0:3 / /archive rw - tmpfs tmpfs rw\n", "0:3", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateMount(tc.info, "/archive", tc.device)
			if (err == nil) != tc.want {
				t.Fatalf("got %v want success=%v", err, tc.want)
			}
		})
	}
}

func TestCapacityEstimateAndQuota(t *testing.T) {
	now := time.Now()
	previous := CapacitySnapshot{CheckedAt: now.Add(-10 * time.Second), UsedBytes: 100}
	next := WithUsage(CapacitySnapshot{CheckedAt: now, AvailableBytes: 1000}, previous, 200, 500, 400)
	if next.Reason != NearCapacity || next.GrowthBytesPerSecond != 10 || next.TimeToFullSeconds == nil || *next.TimeToFullSeconds != 30 {
		t.Fatalf("bad estimate %+v", next)
	}
	exhausted := WithUsage(next, previous, 500, 500, 1)
	if exhausted.Reason != QuotaExhausted {
		t.Fatal(exhausted)
	}
	idle := WithUsage(CapacitySnapshot{CheckedAt: now, AvailableBytes: 1000}, previous, 100, 500, 1)
	if idle.TimeToFullSeconds != nil {
		t.Fatal("invented growth estimate")
	}
}
func TestStorageRejectsMissingMarkerAndSystemMount(t *testing.T) {
	c := StorageConfig{Base: t.TempDir(), HostPath: "/", MountInfo: "/proc/self/mountinfo", VolumeID: "test"}
	if _, err := c.Preflight(); err == nil {
		t.Fatal("system mount accepted")
	}
	c.HostPath = "/not-mounted"
	if _, err := c.Preflight(); err == nil {
		t.Fatal("missing mount accepted")
	}
}

func TestPreflightMarkerAndCapacity(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	dev := uint64(st.Sys().(*syscall.Stat_t).Dev)
	major := ((dev >> 8) & 0xfff) | ((dev >> 32) & 0xfffff000)
	minor := (dev & 0xff) | ((dev >> 12) & 0xffffff00)
	info := filepath.Join(t.TempDir(), "mountinfo")
	// This synthetic host mount table allows real file/statfs operations to be
	// tested without changing any host mounts or treating /tmp as production.
	content := fmt.Sprintf("1 0 999:999 / / rw - ext4 root rw\n2 1 %d:%d / /archive rw - ext4 archive rw\n", major, minor)
	if err = os.WriteFile(info, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c := StorageConfig{Base: base, HostPath: "/archive", MountInfo: info, VolumeID: "fixture", MinFreeBytes: 1 << 62}
	if _, err = c.Preflight(); err == nil || FailureReason(err) != "archive_marker_invalid" {
		t.Fatalf("missing marker: %v", err)
	}
	if err = os.WriteFile(filepath.Join(base, VolumeMarker), []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.Preflight()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.TotalBytes <= 0 || snapshot.AvailableBytes <= 0 || snapshot.Reason != NearCapacity {
		t.Fatal(snapshot)
	}
	entries, _ := os.ReadDir(base)
	if len(entries) != 1 {
		t.Fatal("preflight leaked temporary file")
	}
	c.VolumeID = "other"
	if _, err = c.Preflight(); err == nil {
		t.Fatal("wrong marker accepted")
	}
}

func TestLegacyMarkerIsAcceptedOnlyWhenNewMarkerAbsent(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(t.TempDir(), "mountinfo")
	st, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	dev := uint64(st.Sys().(*syscall.Stat_t).Dev)
	major := ((dev >> 8) & 0xfff) | ((dev >> 32) & 0xfffff000)
	minor := (dev & 0xff) | ((dev >> 12) & 0xffffff00)
	requireWrite := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	requireWrite(info, fmt.Sprintf("1 0 999:999 / / rw - ext4 /dev/root rw\n2 1 %d:%d / /archive rw - ext4 archive rw\n", major, minor))
	requireWrite(filepath.Join(base, ".cyberfield-observation-volume"), "legacy-volume")
	c := StorageConfig{Base: base, HostPath: "/archive", MountInfo: info, VolumeID: "legacy-volume"}
	if _, err := c.Preflight(); err != nil {
		t.Fatal(err)
	}
	requireWrite(filepath.Join(base, VolumeMarker), "wrong-new-volume")
	if _, err := c.Preflight(); err == nil {
		t.Fatal("conflicting new marker accepted")
	}
}
