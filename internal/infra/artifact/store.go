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

	"github.com/pku-asal/cyberfield/internal/core"
)

type Descriptor = core.BundleDescriptor
type Store interface {
	Put(context.Context, io.Reader) (Descriptor, error)
	Open(context.Context, Descriptor) (io.ReadCloser, error)
}
type LocalStore struct{ root string }

func NewLocalStore(root string) *LocalStore { return &LocalStore{root: root} }

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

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
	size, err := io.Copy(io.MultiWriter(tmp, hash), &contextReader{ctx: ctx, r: r})
	if err != nil {
		tmp.Close()
		return Descriptor{}, err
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
	if _, err := os.Stat(target); err == nil {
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
	f, err := os.Open(filepath.Join(s.root, d.Digest+".tar.gz"))
	if err != nil {
		return nil, err
	}
	return f, nil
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
