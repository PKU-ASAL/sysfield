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
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
)

const (
	maxEntries          = 4096
	maxFileSize   int64 = 64 << 20
	maxBundleSize int64 = 256 << 20
)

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
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("bundle entry %q must be regular", rel)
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
		info, err := os.Stat(host)
		if err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		total += info.Size()
		if total > maxBundleSize {
			return nil, core.BundleDescriptor{}, fmt.Errorf("bundle exceeds total size limit")
		}
		mode := int64(0644)
		if info.Mode()&0111 != 0 {
			mode = 0755
		}
		h := &tar.Header{Name: name, Mode: mode, Size: info.Size(), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0), AccessTime: time.Time{}, ChangeTime: time.Time{}, Uid: 0, Gid: 0, Uname: "", Gname: "", Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(h); err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		f, err := os.Open(host)
		if err != nil {
			return nil, core.BundleDescriptor{}, err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return nil, core.BundleDescriptor{}, copyErr
		}
		if closeErr != nil {
			return nil, core.BundleDescriptor{}, closeErr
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
	gz, err := gzip.NewReader(reader)
	if err != nil {
		return fmt.Errorf("open bundle: %w", err)
	}
	defer gz.Close()
	if err := os.MkdirAll(destination, 0700); err != nil {
		return err
	}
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
		target := filepath.Join(destination, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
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
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if written != h.Size {
			return fmt.Errorf("short bundle entry")
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func safeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("unsafe bundle path")
	}
	clean := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe bundle path %q", name)
	}
	return clean, nil
}
