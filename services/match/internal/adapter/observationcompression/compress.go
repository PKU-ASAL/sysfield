// Package observationcompression maintains derived representations outside the
// sensor-owned canonical archive. It never deletes or modifies source evidence.
package observationcompression

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"github.com/klauspost/compress/zstd"
)

const blockBytes = 1 << 20
const maxFrames = 65536
const maxMetadata = 16 << 20

type Frame struct {
	LogicalOffset int64  `json:"logical_offset"`
	LogicalBytes  int64  `json:"logical_bytes"`
	Offset        int64  `json:"offset"`
	Bytes         int64  `json:"bytes"`
	SHA256        string `json:"sha256"`
}
type Representation struct {
	Version       int     `json:"version"`
	Topology      string  `json:"topology"`
	Sequence      uint64  `json:"sequence"`
	LogicalBytes  int64   `json:"logical_bytes"`
	SHA256        string  `json:"sha256"`
	File          string  `json:"file"`
	PhysicalBytes int64   `json:"physical_bytes"`
	Frames        []Frame `json:"frames"`
}

func name(seal archive.SealedSegment) string {
	return fmt.Sprintf("events-%020d-%s.zst", seal.Sequence, seal.SHA256)
}
func validSeal(seal archive.SealedSegment) bool {
	digest, err := hex.DecodeString(seal.SHA256)
	return seal.Version == 1 && seal.Topology != "" && seal.Sequence > 0 && seal.Bytes > 0 && seal.Bytes <= int64(blockBytes)*maxFrames && err == nil && len(digest) == 32 && hex.EncodeToString(digest) == seal.SHA256
}
func digest(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func publish(temp, destination string) error {
	if err := os.Link(temp, destination); err != nil {
		return err
	}
	return syncDir(filepath.Dir(destination))
}

// CompressSealedSegment requires a trusted seal, a confined source directory and
// a distinct maintenance-owned output directory. Each block is a complete zstd
// frame. The bounded sidecar maps original byte offsets without changing IDs.
func CompressSealedSegment(ctx context.Context, source archive.SegmentDirectory, outputDir string, seal archive.SealedSegment) (Representation, error) {
	var out Representation
	if !validSeal(seal) {
		return out, errors.New("invalid compression seal")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	// Compare to the source's durable sidecar, not merely caller-supplied lengths.
	stored, err := archive.LoadSeal(source, seal.Topology, seal.Sequence)
	if err != nil {
		return out, err
	}
	if stored != seal {
		return out, errors.New("seal identity mismatch")
	}
	logical, err := archive.OpenLogicalSegment(source, seal.Topology, seal.Segment)
	if err != nil {
		return out, err
	}
	defer logical.Close()
	info, err := os.Lstat(outputDir)
	if err != nil || !info.IsDir() {
		return out, errors.New("compression directory unavailable")
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return out, err
	}
	defer root.Close()
	// Output may not be the canonical source directory.
	sourceInfo, err := source.Lstat(".")
	if err != nil {
		return out, err
	}
	if os.SameFile(info, sourceInfo) {
		return out, errors.New("compression output must be separate from canonical archive")
	}
	existing, err := Open(ctx, root, seal)
	if err == nil {
		defer existing.Close()
		return existing.representation, nil
	}
	if !os.IsNotExist(err) {
		return out, err
	}
	tmp, err := os.CreateTemp(outputDir, ".compress-")
	if err != nil {
		return out, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(blockBytes))
	if err != nil {
		return out, err
	}
	defer encoder.Close()
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(4*blockBytes))
	if err != nil {
		return out, err
	}
	defer decoder.Close()
	out = Representation{Version: 1, Topology: seal.Topology, Sequence: seal.Sequence, LogicalBytes: seal.Bytes, SHA256: seal.SHA256, File: name(seal)}
	all := sha256.New()
	for offset := int64(0); offset < seal.Bytes; {
		if err = ctx.Err(); err != nil {
			return Representation{}, err
		}
		size := min(int64(blockBytes), seal.Bytes-offset)
		raw := make([]byte, int(size))
		if _, err = logical.ReadAt(raw, offset); err != nil {
			return Representation{}, err
		}
		encoded := encoder.EncodeAll(raw, nil)
		verified, e := decoder.DecodeAll(encoded, nil)
		if e != nil || int64(len(verified)) != size || digest(verified) != digest(raw) {
			return Representation{}, errors.New("compressed frame verification failed")
		}
		all.Write(verified)
		if _, err = tmp.Write(encoded); err != nil {
			return Representation{}, err
		}
		out.Frames = append(out.Frames, Frame{LogicalOffset: offset, LogicalBytes: size, Offset: out.PhysicalBytes, Bytes: int64(len(encoded)), SHA256: digest(raw)})
		out.PhysicalBytes += int64(len(encoded))
		offset += size
	}
	if hex.EncodeToString(all.Sum(nil)) != seal.SHA256 {
		return Representation{}, errors.New("compressed logical checksum mismatch")
	}
	if err = tmp.Sync(); err != nil {
		return Representation{}, err
	}
	if err = ctx.Err(); err != nil {
		return Representation{}, err
	}
	if err = publish(tmp.Name(), filepath.Join(outputDir, out.File)); err != nil {
		if !os.IsExist(err) {
			return Representation{}, err
		}
		// A prior crash may leave only the immutable data object. Compare bytes
		// before allowing its metadata to be published; never overwrite conflicts.
		candidate, e := openRegular(root, out.File)
		if e != nil {
			return Representation{}, e
		}
		h := sha256.New()
		n, e := io.Copy(h, io.NewSectionReader(candidate, 0, out.PhysicalBytes+1))
		candidate.Close()
		expected := sha256.New()
		_, e2 := io.Copy(expected, io.NewSectionReader(tmp, 0, out.PhysicalBytes))
		if e != nil || e2 != nil || n != out.PhysicalBytes || hex.EncodeToString(h.Sum(nil)) != hex.EncodeToString(expected.Sum(nil)) {
			return Representation{}, errors.New("conflicting compressed object")
		}
	}
	raw, err := json.Marshal(out)
	if err != nil || len(raw) > maxMetadata {
		return Representation{}, errors.New("compression metadata too large")
	}
	meta, err := os.CreateTemp(outputDir, ".compress-meta-")
	if err != nil {
		return Representation{}, err
	}
	defer os.Remove(meta.Name())
	defer meta.Close()
	if _, err = meta.Write(append(raw, '\n')); err != nil {
		return Representation{}, err
	}
	if err = meta.Sync(); err != nil {
		return Representation{}, err
	}
	if err = ctx.Err(); err != nil {
		return Representation{}, err
	}
	if err = publish(meta.Name(), filepath.Join(outputDir, out.File+".json")); err != nil && !os.IsExist(err) {
		return Representation{}, err
	}
	if err = syncDir(outputDir); err != nil {
		return Representation{}, err
	}
	reader, err := Open(ctx, root, seal)
	if err != nil {
		return Representation{}, err
	}
	defer reader.Close()
	return reader.representation, nil
}
func openRegular(root archive.SegmentDirectory, path string) (*os.File, error) {
	before, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("representation is not regular")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, errors.New("representation changed")
	}
	return f, nil
}
