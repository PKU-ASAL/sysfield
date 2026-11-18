// Package scenario holds the semantics of a published scenario bundle: what
// shape a bundle must have to be usable, and the digest that makes a
// published revision immutable. It imports the standard library only.
//
// Parsing the bundle's YAML files is deliberately not a core concern: the
// adapter layer reads the bundle directory and hands core an already-decoded
// map of path to content. Core never touches a filesystem or a YAML decoder.
package scenario

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strings"
	"time"
)

// BundleFiles is a scenario bundle already read off disk: path (relative to
// the bundle root, forward-slash separated) to raw content. No file IO enters
// core; something upstream of this package did the reading.
type BundleFiles map[string][]byte

// TopologyDirectoryPrefix is the one required part of a bundle. Everything
// under it is a topology project that the runtime alone interprets;
// sysfield checks for a nonempty root HCL file so assets or submodules alone
// cannot be mistaken for a deployable project.
const TopologyDirectoryPrefix = "sysbox/"

// ErrIncompleteBundle is the sentinel every ShapeError wraps, so a caller that
// only needs "was this bundle usable" can check with errors.Is without
// inspecting which paths were missing.
var ErrIncompleteBundle = errors.New("赛题文件不完整")

// ErrNotFound reports that a scenario revision id resolves to no published
// revision. It lives in core so the app layer can recognise a missing scenario
// without importing the storage adapter's own sentinel — adapters map their
// "no such row" onto this.
var ErrNotFound = errors.New("赛题版本不存在")

// ErrInUse reports that a scenario revision cannot be removed because a
// campaign already references it. Campaign history owns that reference, so
// removal must never cascade through it.
var ErrInUse = errors.New("赛题已被比赛引用，无法删除")

// ShapeError reports which required paths a bundle is missing. It carries the
// missing paths as data rather than only prose, so a caller such as the
// publish use case can report exactly what to fix.
type ShapeError struct {
	Missing []string
}

func (e *ShapeError) Error() string {
	return fmt.Sprintf("%s: missing %s", ErrIncompleteBundle, strings.Join(e.Missing, ", "))
}

// Is lets errors.Is(err, ErrIncompleteBundle) succeed for any ShapeError,
// regardless of which paths it names.
func (e *ShapeError) Is(target error) bool { return target == ErrIncompleteBundle }

// UserMessage identifies the missing part without exposing internal diagnostics.
func (e *ShapeError) UserMessage() string {
	return "赛题文件不完整：请在 sysbox/ 目录根部提供至少一个非空的 .hcl 拓扑文件"
}

// ValidateShape requires a nonempty root HCL file in the topology project.
// The runtime owns HCL syntax and topology semantics. Competition YAML is validated separately by the HTTP adapter.
func ValidateShape(files BundleFiles) error {
	if err := ValidatePaths(files); err != nil {
		return err
	}
	hasTopologyFile := false
	for path, content := range files {
		if !strings.HasPrefix(path, TopologyDirectoryPrefix) {
			continue
		}
		relative := strings.TrimPrefix(path, TopologyDirectoryPrefix)
		if relative == "" {
			continue
		}
		hasTopologyFile = true
		if !strings.Contains(relative, "/") && strings.HasSuffix(relative, ".hcl") && len(bytes.TrimSpace(content)) > 0 {
			return nil
		}
	}
	if !hasTopologyFile {
		return &ShapeError{Missing: []string{TopologyDirectoryPrefix}}
	}
	return &ShapeError{Missing: []string{"sysbox/*.hcl"}}
}

// ComputeDigest returns a deterministic digest over a bundle's files: same
// contents in, same digest out, regardless of the input map's iteration
// order. Paths are sorted before hashing, and each path/content pair is
// length-prefixed so that {"ab":"c"} and {"a":"bc"} cannot collide the way a
// naive concatenation would let them.
func ComputeDigest(files BundleFiles) string {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	h := sha256.New()
	for _, path := range paths {
		writeLengthPrefixed(h, []byte(path))
		writeLengthPrefixed(h, files[path])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func writeLengthPrefixed(h hash.Hash, b []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(b)))
	h.Write(length[:])
	h.Write(b)
}

// ErrInvalidRevision reports a Revision constructed with an unusable identity
// (independent of whether the bundle's shape is valid).
var ErrInvalidRevision = errors.New("invalid scenario revision")

// Revision is the immutable identity of a published scenario. Fields mirror
// the scenarios table exactly: revision_id, digest, bundle_ref, published_at,
// metadata. There is no lifecycle here; publishing produces one and nothing
// ever mutates it afterward.
type Revision struct {
	RevisionID  string
	Digest      string
	BundleRef   string
	PublishedAt time.Time
	Metadata    map[string]string
}

// NewRevision is core's share of "publish": validate the bundle's shape,
// compute its digest, and assemble the immutable revision value. It does not
// store anything — the adapter layer owns turning this value into a database
// row and the bundle into whatever bundle_ref points at.
func NewRevision(revisionID, bundleRef string, files BundleFiles, metadata map[string]string, publishedAt time.Time) (Revision, error) {
	if revisionID == "" {
		return Revision{}, fmt.Errorf("%w: empty revision id", ErrInvalidRevision)
	}
	if bundleRef == "" {
		return Revision{}, fmt.Errorf("%w: empty bundle ref", ErrInvalidRevision)
	}
	if err := ValidateShape(files); err != nil {
		return Revision{}, err
	}

	// Cloned so that the caller mutating its own map afterward cannot reach
	// into a value that is supposed to be immutable once published.
	cloned := make(map[string]string, len(metadata))
	for k, v := range metadata {
		cloned[k] = v
	}

	return Revision{
		RevisionID:  revisionID,
		Digest:      ComputeDigest(files),
		BundleRef:   bundleRef,
		PublishedAt: publishedAt,
		Metadata:    cloned,
	}, nil
}
