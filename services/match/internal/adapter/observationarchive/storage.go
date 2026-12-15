package observationarchive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const VolumeMarker = ".sysfield-observation-volume"
const (
	MountMissing       = "archive_mount_missing"
	StorageUnavailable = "archive_storage_unavailable"
	NearCapacity       = "archive_near_capacity"
	QuotaExhausted     = "archive_quota_exhausted"
)

var ErrArchiveQuota = errors.New("observation archive quota exceeded; evidence retained")

type StorageConfig struct {
	Base, HostPath, MountInfo, VolumeID string
	MinFreeBytes                        int64
}
type CapacitySnapshot struct {
	CheckedAt            time.Time `json:"checked_at"`
	TotalBytes           int64     `json:"total_bytes"`
	FreeBytes            int64     `json:"free_bytes"`
	AvailableBytes       int64     `json:"available_bytes"`
	UsedBytes            int64     `json:"archive_bytes"`
	QuotaBytes           int64     `json:"quota_bytes"`
	GrowthBytesPerSecond float64   `json:"growth_bytes_per_second"`
	TimeToFullSeconds    *float64  `json:"time_to_full_seconds,omitempty"`
	Reason               string    `json:"reason,omitempty"`
}
type StorageError struct{ Reason string }

func (e *StorageError) Error() string  { return e.Reason }
func storageError(reason string) error { return &StorageError{Reason: reason} }
func FailureReason(err error) string {
	var failure *StorageError
	if errors.As(err, &failure) {
		return failure.Reason
	}
	if errors.Is(err, ErrArchiveQuota) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return QuotaExhausted
	}
	if errors.Is(err, syscall.EROFS) {
		return "archive_read_only"
	}
	return "source_unready"
}
func boundedFile(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, errors.New("metadata is not regular")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("metadata limit exceeded")
	}
	return raw, nil
}
func mountPath(path string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(path)
}
func hasOption(raw, option string) bool {
	for _, v := range strings.Split(raw, ",") {
		if v == option {
			return true
		}
	}
	return false
}
func validateMount(info, path, device string) error {
	rootDevice := ""
	targetDevice := ""
	filesystem := ""
	writable := false
	matches := 0
	for _, line := range strings.Split(info, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		sep := -1
		for i, v := range fields {
			if v == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || sep+3 >= len(fields) {
			continue
		}
		point := mountPath(fields[4])
		if point == "/" {
			rootDevice = fields[2]
		}
		if point == path {
			matches++
			targetDevice = fields[2]
			filesystem = fields[sep+1]
			writable = hasOption(fields[5], "rw") && hasOption(fields[sep+3], "rw")
		}
	}
	if matches != 1 || rootDevice == "" || targetDevice == rootDevice || device != targetDevice {
		return storageError(MountMissing)
	}
	switch filesystem {
	case "tmpfs", "ramfs", "overlay", "overlayfs":
		return storageError(MountMissing)
	}
	if !writable {
		return storageError("archive_read_only")
	}
	return nil
}
func (c StorageConfig) Validate() error {
	if !filepath.IsAbs(c.Base) || !filepath.IsAbs(c.HostPath) || c.VolumeID == "" || len(c.VolumeID) > 256 || strings.TrimSpace(c.VolumeID) != c.VolumeID || c.MinFreeBytes < 0 {
		return storageError(MountMissing)
	}
	base, err := filepath.EvalSymlinks(c.Base)
	if err != nil || base != filepath.Clean(c.Base) {
		return storageError(MountMissing)
	}
	stat, err := os.Stat(c.Base)
	if err != nil || !stat.IsDir() {
		return storageError(MountMissing)
	}
	dev := uint64(stat.Sys().(*syscall.Stat_t).Dev)
	major := ((dev >> 8) & 0xfff) | ((dev >> 32) & 0xfffff000)
	minor := (dev & 0xff) | ((dev >> 12) & 0xffffff00)
	info, err := boundedFile(c.MountInfo, 8<<20)
	if err != nil {
		return storageError(MountMissing)
	}
	if err = validateMount(string(info), filepath.Clean(c.HostPath), fmt.Sprintf("%d:%d", major, minor)); err != nil {
		return err
	}
	marker, err := boundedFile(filepath.Join(c.Base, VolumeMarker), 257)
	if errors.Is(err, os.ErrNotExist) {
		// A verified legacy mount marker does not change archive identity.
		marker, err = boundedFile(filepath.Join(c.Base, ".cyberfield-observation-volume"), 257)
	}
	if err != nil || strings.TrimSpace(string(marker)) != c.VolumeID {
		return storageError("archive_marker_invalid")
	}
	return nil
}

// Preflight is called only before capture starts. No source event or queue
// callback invokes filesystem probes, mount reads or marker checks.
func (c StorageConfig) Preflight() (CapacitySnapshot, error) {
	snapshot, err := c.Sample()
	if err != nil {
		return snapshot, err
	}
	f, err := os.CreateTemp(c.Base, ".archive-preflight-")
	if err != nil {
		return snapshot, storageError("archive_not_writable")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write([]byte{0}); err == nil {
		err = f.Sync()
	}
	if err != nil {
		return snapshot, storageError("archive_not_writable")
	}
	snapshot.UsedBytes, err = archiveBytes(filepath.Join(c.Base, "observations"))
	if err != nil {
		return snapshot, storageError(StorageUnavailable)
	}
	return snapshot, nil
}
func (c StorageConfig) Sample() (CapacitySnapshot, error) {
	snapshot := CapacitySnapshot{CheckedAt: time.Now().UTC()}
	if err := c.Validate(); err != nil {
		snapshot.Reason = FailureReason(err)
		return snapshot, err
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(c.Base, &stat); err != nil {
		snapshot.Reason = StorageUnavailable
		return snapshot, storageError(StorageUnavailable)
	}
	snapshot.TotalBytes = int64(stat.Blocks) * int64(stat.Bsize)
	snapshot.FreeBytes = int64(stat.Bfree) * int64(stat.Bsize)
	snapshot.AvailableBytes = int64(stat.Bavail) * int64(stat.Bsize)
	if stat.Flags&1 != 0 {
		snapshot.Reason = "archive_read_only"
		return snapshot, storageError(snapshot.Reason)
	}
	if snapshot.AvailableBytes <= 0 {
		snapshot.Reason = QuotaExhausted
		return snapshot, storageError(snapshot.Reason)
	}
	if snapshot.AvailableBytes < c.MinFreeBytes {
		snapshot.Reason = NearCapacity
	}
	return snapshot, nil
}

// WithUsage combines a filesystem probe with immutable writer counters. A
// recent positive growth rate estimates capacity; no rate means no estimate.
func WithUsage(next, previous CapacitySnapshot, used, quota, minFree int64) CapacitySnapshot {
	next.UsedBytes = used
	next.QuotaBytes = quota
	remaining := min(next.AvailableBytes, max(int64(0), quota-used))
	if next.Reason == "" && remaining < minFree {
		next.Reason = NearCapacity
	}
	if used >= quota && quota > 0 && (next.Reason == "" || next.Reason == NearCapacity) {
		next.Reason = QuotaExhausted
	}
	seconds := next.CheckedAt.Sub(previous.CheckedAt).Seconds()
	if !previous.CheckedAt.IsZero() && seconds > 0 && used > previous.UsedBytes {
		next.GrowthBytesPerSecond = float64(used-previous.UsedBytes) / seconds
		eta := float64(remaining) / next.GrowthBytesPerSecond
		next.TimeToFullSeconds = &eta
	}
	return next
}
