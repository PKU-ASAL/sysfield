package observationarchive

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

type SealedSegment struct {
	Version  int    `json:"version"`
	Topology string `json:"topology"`
	Segment
	SHA256   string    `json:"sha256"`
	Events   int64     `json:"events"`
	SealedAt time.Time `json:"sealed_at"`
}

func sealName(sequence uint64) string { return fmt.Sprintf("seal-%020d.json", sequence) }

type localDirectory struct{ path string }

func (d localDirectory) Open(name string) (*os.File, error) {
	return os.Open(filepath.Join(d.path, name))
}
func (d localDirectory) Lstat(name string) (os.FileInfo, error) {
	return os.Lstat(filepath.Join(d.path, name))
}

// Seal must run on the source's sole Writer while it owns the archive lock.
// Retiring an open file is brief; hashing and publication never hold append's
// mutex. Historical offline files require their own exclusive source ownership.
func (w *Writer) Seal(topology string, sequence uint64) (SealedSegment, error) {
	if !validTopology(topology) || sequence == 0 {
		return SealedSegment{}, fmt.Errorf("invalid seal identity")
	}
	w.mu.Lock()
	manifest, err := Load(w.base, topology)
	var segment Segment
	if err == nil {
		for _, s := range manifest.Segments {
			if s.Sequence == sequence {
				segment = s
				break
			}
		}
	}
	if err == nil && segment.Sequence == 0 {
		err = fmt.Errorf("segment not committed")
	}
	if err == nil {
		if f := w.files[topology]; f != nil && filepath.Base(f.Name()) == segment.File {
			// Removing the handle prevents any future append even if sync/close fails.
			delete(w.files, topology)
			err = w.syncFile(f)
			closeErr := f.Close()
			if err == nil {
				err = closeErr
			}
		}
	}
	w.mu.Unlock()
	if err != nil {
		return SealedSegment{}, err
	}
	dir := filepath.Join(w.base, "observations", topology)
	root := localDirectory{dir}
	f, err := openRegular(root, segment.File)
	if err != nil {
		return SealedSegment{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() != segment.Bytes {
		return SealedSegment{}, fmt.Errorf("seal requires exact committed length")
	}
	if err = w.syncFile(f); err != nil {
		return SealedSegment{}, err
	}
	hash := sha256.New()
	reader := bufio.NewReader(io.TeeReader(io.NewSectionReader(f, 0, segment.Bytes), hash))
	var count, bytes int64
	for bytes < segment.Bytes {
		line, e := ReadLine(reader)
		if e != nil {
			return SealedSegment{}, fmt.Errorf("incomplete segment: %w", e)
		}
		var event map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &event) != nil || event == nil {
			return SealedSegment{}, fmt.Errorf("invalid sealed event")
		}
		bytes += int64(len(line))
		count++
	}
	if bytes != segment.Bytes {
		return SealedSegment{}, fmt.Errorf("seal exceeds watermark")
	}
	seal := SealedSegment{Version: 1, Topology: topology, Segment: segment, SHA256: hex.EncodeToString(hash.Sum(nil)), Events: count, SealedAt: time.Now().UTC()}
	existing, err := loadSeal(root, topology, sequence)
	if err == nil {
		if existing.Segment != segment || existing.SHA256 != seal.SHA256 || existing.Events != count {
			return SealedSegment{}, fmt.Errorf("conflicting seal")
		}
		if err = syncDirectory(dir); err != nil {
			return SealedSegment{}, err
		}
		return existing, nil
	}
	if !os.IsNotExist(err) {
		return SealedSegment{}, err
	}
	raw, err := json.Marshal(seal)
	if err != nil {
		return SealedSegment{}, err
	}
	tmp, err := os.CreateTemp(dir, ".seal-")
	if err != nil {
		return SealedSegment{}, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(raw, '\n')); err == nil {
		err = w.syncFile(tmp)
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return SealedSegment{}, err
	}
	// Link publishes without overwriting a concurrently published immutable seal.
	if err = os.Link(tmp.Name(), filepath.Join(dir, sealName(sequence))); err != nil {
		if os.IsExist(err) {
			return w.Seal(topology, sequence)
		}
		return SealedSegment{}, err
	}
	if err = syncDirectory(dir); err != nil {
		return SealedSegment{}, err
	}
	return seal, nil
}
