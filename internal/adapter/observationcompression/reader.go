package observationcompression

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/klauspost/compress/zstd"
	archive "github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
)

type Reader struct {
	mu             sync.Mutex
	file           *os.File
	decoder        *zstd.Decoder
	representation Representation
	closed         bool
}

// Open verifies every bounded frame and the full logical digest before serving
// random reads. The manifest is still the sole authority for snapshot prefixes.
func Open(ctx context.Context, root archive.SegmentDirectory, seal archive.SealedSegment) (*Reader, error) {
	if !validSeal(seal) {
		return nil, errors.New("invalid compression seal")
	}
	meta, err := openRegular(root, name(seal)+".json")
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(meta, maxMetadata+1))
	meta.Close()
	if err != nil {
		return nil, err
	}
	var rep Representation
	if len(raw) > maxMetadata || json.Unmarshal(raw, &rep) != nil || rep.Version != 1 || rep.Topology != seal.Topology || rep.Sequence != seal.Sequence || rep.SHA256 != seal.SHA256 || rep.LogicalBytes != seal.Bytes || rep.File != name(seal) || len(rep.Frames) == 0 || len(rep.Frames) > maxFrames {
		return nil, errors.New("invalid compression metadata")
	}
	logical, physical := int64(0), int64(0)
	for _, f := range rep.Frames {
		if f.LogicalOffset != logical || f.Offset != physical || f.LogicalBytes <= 0 || f.LogicalBytes > blockBytes || f.Bytes <= 0 || f.Bytes > 2*blockBytes || len(f.SHA256) != 64 {
			return nil, errors.New("invalid frame index")
		}
		logical += f.LogicalBytes
		physical += f.Bytes
	}
	if logical != seal.Bytes || physical != rep.PhysicalBytes {
		return nil, errors.New("frame index length mismatch")
	}
	file, err := openRegular(root, rep.File)
	if err != nil {
		return nil, err
	}
	st, err := file.Stat()
	if err != nil || st.Size() != rep.PhysicalBytes {
		file.Close()
		return nil, errors.New("compressed file length mismatch")
	}
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(4*blockBytes))
	if err != nil {
		file.Close()
		return nil, err
	}
	r := &Reader{file: file, decoder: decoder, representation: rep}
	success := false
	defer func() {
		if !success {
			r.Close()
		}
	}()
	h := sha256.New()
	for _, f := range rep.Frames {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		block, e := r.frame(f)
		if e != nil {
			return nil, e
		}
		h.Write(block)
	}
	if hex.EncodeToString(h.Sum(nil)) != seal.SHA256 {
		return nil, errors.New("compressed checksum mismatch")
	}
	success = true
	return r, nil
}
func (r *Reader) frame(f Frame) ([]byte, error) {
	encoded := make([]byte, int(f.Bytes))
	if _, err := r.file.ReadAt(encoded, f.Offset); err != nil {
		return nil, err
	}
	raw, err := r.decoder.DecodeAll(encoded, nil)
	if err != nil || int64(len(raw)) != f.LogicalBytes || digest(raw) != f.SHA256 {
		return nil, errors.New("compressed frame checksum mismatch")
	}
	return raw, nil
}
func (r *Reader) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, os.ErrClosed
	}
	if offset < 0 {
		return 0, errors.New("negative logical offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if offset >= r.representation.LogicalBytes {
		return 0, io.EOF
	}
	index := sort.Search(len(r.representation.Frames), func(i int) bool { f := r.representation.Frames[i]; return f.LogicalOffset+f.LogicalBytes > offset })
	n := 0
	for index < len(r.representation.Frames) && n < len(p) {
		f := r.representation.Frames[index]
		raw, err := r.frame(f)
		if err != nil {
			return n, err
		}
		count := copy(p[n:], raw[offset-f.LogicalOffset:])
		n += count
		offset += int64(count)
		index++
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
func (r *Reader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	r.decoder.Close()
	return r.file.Close()
}
