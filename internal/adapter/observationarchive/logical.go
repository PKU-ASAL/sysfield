package observationarchive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// SegmentDirectory is satisfied by os.Root in consumers, without requiring the
// embedded sensor package to depend on Go APIs newer than pinned Tetragon.
type SegmentDirectory interface {
	Open(string) (*os.File, error)
	Lstat(string) (os.FileInfo, error)
}
type LogicalSegment struct {
	file   *os.File
	length int64
}

func (r *LogicalSegment) Close() error { return r.file.Close() }
func (r *LogicalSegment) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, fmt.Errorf("negative logical offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if offset >= r.length {
		return 0, io.EOF
	}
	short := int64(len(p)) > r.length-offset
	if short {
		p = p[:r.length-offset]
	}
	n, err := r.file.ReadAt(p, offset)
	if err == nil && short {
		err = io.EOF
	}
	return n, err
}
func validSegment(s Segment) bool {
	return s.Sequence > 0 && s.Bytes >= 0 && s.File == fmt.Sprintf("events-%020d.jsonl", s.Sequence)
}
func openRegular(root SegmentDirectory, name string) (*os.File, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("archive object is not regular")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		f.Close()
		return nil, fmt.Errorf("archive object changed")
	}
	return f, nil
}
func loadSeal(root SegmentDirectory, topology string, sequence uint64) (SealedSegment, error) {
	var seal SealedSegment
	f, err := openRegular(root, sealName(sequence))
	if err != nil {
		return seal, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return seal, err
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &seal) != nil || seal.Version != 1 || seal.Topology != topology || seal.Sequence != sequence || !validSegment(seal.Segment) || seal.Events < 0 || seal.SealedAt.IsZero() {
		return seal, fmt.Errorf("invalid segment seal")
	}
	digest, err := hex.DecodeString(seal.SHA256)
	if err != nil || len(digest) != 32 {
		return seal, fmt.Errorf("invalid seal digest")
	}
	return seal, nil
}

// OpenLogicalSegment exposes only the committed prefix. A later seal may cover
// more bytes than an older export snapshot; verify the seal then bound the view.
func OpenLogicalSegment(root SegmentDirectory, topology string, segment Segment) (*LogicalSegment, error) {
	if !validTopology(topology) || !validSegment(segment) {
		return nil, fmt.Errorf("invalid logical segment")
	}
	f, err := openRegular(root, segment.File)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	st, err := f.Stat()
	if err != nil || st.Size() < segment.Bytes {
		return nil, fmt.Errorf("truncated logical segment")
	}
	seal, err := loadSeal(root, topology, segment.Sequence)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		st, err = f.Stat()
		if err != nil {
			return nil, err
		}
		if seal.Bytes < segment.Bytes || st.Size() != seal.Bytes {
			return nil, fmt.Errorf("seal length mismatch")
		}
		h := sha256.New()
		n, err := io.Copy(h, io.NewSectionReader(f, 0, seal.Bytes))
		if err != nil || n != seal.Bytes || hex.EncodeToString(h.Sum(nil)) != seal.SHA256 {
			return nil, fmt.Errorf("seal checksum mismatch")
		}
	}
	ok = true
	return &LogicalSegment{file: f, length: segment.Bytes}, nil
}

// LoadSeal reads a published seal from a confined source directory. Consumers
// still verify bytes with OpenLogicalSegment before deriving representations.
func LoadSeal(root SegmentDirectory, topology string, sequence uint64) (SealedSegment, error) {
	if !validTopology(topology) || sequence == 0 {
		return SealedSegment{}, fmt.Errorf("invalid seal identity")
	}
	return loadSeal(root, topology, sequence)
}
