package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

type Descriptor = scenario.BundleDescriptor
type Store interface {
	Put(context.Context, io.Reader) (Descriptor, error)
	Open(context.Context, Descriptor) (io.ReadCloser, error)
}
type LocalStore struct{ root string }

const maxArchiveSize int64 = 128 << 20

func NewLocalStore(root string) *LocalStore { return &LocalStore{root: root} }

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var openArtifactFile = os.Open

func (s *LocalStore) Put(ctx context.Context, r io.Reader) (Descriptor, error) {
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return Descriptor{}, err
	}
	if err := os.Chmod(s.root, 0700); err != nil {
		return Descriptor{}, err
	}
	tmp, err := os.CreateTemp(s.root, ".bundle-*")
	if err != nil {
		return Descriptor{}, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return Descriptor{}, err
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(&contextReader{ctx: ctx, r: r}, maxArchiveSize+1))
	if err != nil {
		tmp.Close()
		return Descriptor{}, err
	}
	if size > maxArchiveSize {
		tmp.Close()
		return Descriptor{}, fmt.Errorf("bundle archive exceeds size limit")
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Descriptor{}, err
	}
	if err := tmp.Close(); err != nil {
		return Descriptor{}, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	target := filepath.Join(s.root, digest+".tar.gz")
	if info, err := os.Stat(target); err == nil {
		if info.Size() != size {
			return Descriptor{}, fmt.Errorf("bundle integrity mismatch")
		}
		existing, err := os.Open(target)
		if err != nil {
			return Descriptor{}, err
		}
		actual, err := hashReader(existing, maxArchiveSize)
		existing.Close()
		if err != nil || actual != digest {
			return Descriptor{}, fmt.Errorf("bundle integrity mismatch")
		}
		return Descriptor{Digest: digest, Ref: "sha256:" + digest, Size: size, ManifestVersion: 1}, nil
	}
	if err := os.Rename(name, target); err != nil {
		return Descriptor{}, err
	}
	dir, err := os.Open(s.root)
	if err == nil {
		err = dir.Sync()
		dir.Close()
	}
	if err != nil {
		return Descriptor{}, err
	}
	return Descriptor{Digest: digest, Ref: "sha256:" + digest, Size: size, ManifestVersion: 1}, nil
}
func (s *LocalStore) Open(ctx context.Context, d Descriptor) (io.ReadCloser, error) {
	if !digestPattern.MatchString(d.Digest) || d.Ref != "sha256:"+d.Digest {
		return nil, fmt.Errorf("invalid bundle reference")
	}
	path := filepath.Join(s.root, d.Digest+".tar.gz")
	f, err := openArtifactFile(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Size() != d.Size || info.Size() > maxArchiveSize {
		f.Close()
		return nil, fmt.Errorf("bundle integrity mismatch")
	}
	actual, err := hashReader(&contextReader{ctx: ctx, r: f}, maxArchiveSize)
	if err != nil || actual != d.Digest {
		f.Close()
		return nil, fmt.Errorf("bundle integrity mismatch")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func hashReader(r io.Reader, limit int64) (string, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", fmt.Errorf("bundle archive exceeds size limit")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.r.Read(p)
	}
}
