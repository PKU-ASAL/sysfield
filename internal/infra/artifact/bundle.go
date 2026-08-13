package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
)

const (
	maxEntries          = 4096
	maxFileSize   int64 = 64 << 20
	maxBundleSize int64 = 256 << 20
)

var syncArtifactPath = func(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func BuildBundle(root string) ([]byte, core.BundleDescriptor, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, core.BundleDescriptor{}, fmt.Errorf("scenario root must be a directory")
	}
	var names []string
	err = filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == root {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("bundle entry %q must be regular", rel)
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
			return fmt.Errorf("bundle entry %q is a hardlink", rel)
		}
		if info.Size() > maxFileSize {
			return fmt.Errorf("bundle entry %q exceeds file size limit", rel)
		}
		names = append(names, rel)
		if len(names) > maxEntries {
			return fmt.Errorf("bundle exceeds entry limit")
		}
		return nil
	})
	if err != nil {
		return nil, core.BundleDescriptor{}, err
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	gz.Header.ModTime = time.Unix(0, 0)
	gz.Header.OS = 255
	tw := tar.NewWriter(gz)
	var total int64
	for _, name := range names {
		host := filepath.Join(root, filepath.FromSlash(name))
		before, err := os.Lstat(host)
		if err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		if err != nil || !before.Mode().IsRegular() {
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle entry %q changed", name)
		}
		if stat, ok := before.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle entry %q is a hardlink", name)
		}
		total += before.Size()
		if total > maxBundleSize {
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle exceeds total size limit")
		}
		mode := int64(0644)
		if before.Mode()&0111 != 0 {
			mode = 0755
		}
		h := &tar.Header{Name: name, Mode: mode, Size: before.Size(), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0), AccessTime: time.Time{}, ChangeTime: time.Time{}, Uid: 0, Gid: 0, Uname: "", Gname: "", Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(h); err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		f, err := os.Open(host)
		if err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		after, err := f.Stat()
		if err != nil || !os.SameFile(before, after) || after.Size() != before.Size() || !after.Mode().IsRegular() {
			f.Close()
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle entry %q changed", name)
		}
		if stat, ok := after.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
			f.Close()
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle entry %q is a hardlink", name)
		}
		written, copyErr := io.CopyN(tw, f, before.Size())
		closeErr := f.Close()
		if copyErr != nil {
			return nil, core.BundleDescriptor{}, copyErr
		}
		if closeErr != nil {
			return nil, core.BundleDescriptor{}, closeErr
		}
		if written != before.Size() {
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle entry %q changed", name)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, core.BundleDescriptor{}, err
	}
	if err := gz.Close(); err != nil {
		return nil, core.BundleDescriptor{}, err
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return append([]byte(nil), raw...), core.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: int64(len(raw)), ManifestVersion: 1}, nil
}

func ExtractBundle(reader io.Reader, destination string) error {
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("bundle destination already exists")
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, ".bundle-extract-")
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(temp)
		}
	}()
	gz, err := gzip.NewReader(reader)
	if err != nil {
		return fmt.Errorf("open bundle: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := map[string]struct{}{}
	var count int
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read bundle: %w", err)
		}
		count++
		if count > maxEntries {
			return fmt.Errorf("bundle exceeds entry limit")
		}
		name, err := safeArchivePath(h.Name)
		if err != nil {
			return err
		}
		if _, ok := seen[name]; ok {
			return fmt.Errorf("duplicate bundle path %q", name)
		}
		seen[name] = struct{}{}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return fmt.Errorf("bundle entry %q must be regular", name)
		}
		if h.Size < 0 || h.Size > maxFileSize {
			return fmt.Errorf("bundle entry %q exceeds file size limit", name)
		}
		total += h.Size
		if total > maxBundleSize {
			return fmt.Errorf("bundle exceeds total size limit")
		}
		target := filepath.Join(temp, filepath.FromSlash(name))
		if err := safeMkdirParents(temp, filepath.Dir(target)); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if h.Mode&0111 != 0 {
			mode = 0755
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		written, copyErr := io.CopyN(f, tr, h.Size)
		syncErr := f.Sync()
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if written != h.Size {
			return fmt.Errorf("short bundle entry")
		}
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if err := syncDirectoryTree(temp); err != nil {
		return err
	}
	if err := os.Rename(temp, destination); err != nil {
		return err
	}
	if err := syncArtifactPath(parent); err != nil {
		return err
	}
	complete = true
	return nil
}

func syncDirectoryTree(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			dirs = append(dirs, name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, dir := range dirs {
		if err := syncArtifactPath(dir); err != nil {
			return err
		}
	}
	return nil
}

func safeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("unsafe bundle path")
	}
	normalized := strings.ReplaceAll(name, "\\", "/")
	clean := path.Clean(normalized)
	if clean != normalized {
		return "", fmt.Errorf("bundle path %q is not canonical", name)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe bundle path %q", name)
	}
	return clean, nil
}

func safeMkdirParents(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	current := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "." || part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			if err := os.Mkdir(current, 0700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe extraction directory")
		}
	}
	return nil
}
