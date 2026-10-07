package observationarchive

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Segment struct {
	Sequence uint64 `json:"sequence"`
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
}
type Manifest struct {
	Version  int       `json:"version"`
	Segments []Segment `json:"segments"`
}
type Record struct {
	ID, Line string
	Offset   int64
}
type Writer struct {
	base       string
	maxBytes   int64
	maxOpen    int
	mu         sync.Mutex
	files      map[string]*os.File
	totalLimit int64
	used       int64
	measured   bool
}

func NewWriter(base string, maxBytes int64, maxOpen int) *Writer {
	return &Writer{base: base, maxBytes: maxBytes, maxOpen: maxOpen, totalLimit: 8 << 30, files: map[string]*os.File{}}
}
func (w *Writer) Append(topology, line string) (result error) {
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &doc) != nil || doc == nil {
		return fmt.Errorf("invalid observation json")
	}
	if !validTopology(topology) {
		return fmt.Errorf("invalid topology")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	defer func() {
		if result != nil {
			if f := w.files[topology]; f != nil {
				f.Close()
				delete(w.files, topology)
			}
		}
	}()
	dir := filepath.Join(w.base, "observations", topology)
	if err := mkdirSync(dir); err != nil {
		return err
	}
	m, err := Load(w.base, topology)
	if err != nil {
		return err
	}
	f := w.files[topology]
	if f != nil {
		st, e := f.Stat()
		if e != nil {
			return e
		}
		if st.Size()+int64(len(line)+1) > w.maxBytes {
			if err := f.Close(); err != nil {
				return err
			}
			delete(w.files, topology)
			f = nil
		}
	}
	if f == nil {
		if len(w.files) >= w.maxOpen {
			for name, open := range w.files {
				if e := open.Close(); e != nil {
					return e
				}
				delete(w.files, name)
				break
			}
		}
		seq := uint64(1)
		if len(m.Segments) > 0 {
			seq = m.Segments[len(m.Segments)-1].Sequence + 1
		}
		var name string
		for {
			name = fmt.Sprintf("events-%020d.jsonl", seq)
			f, err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if os.IsExist(err) {
				seq++
				continue
			}
			if err != nil {
				return err
			}
			break
		}
		w.files[topology] = f
		m.Segments = append(m.Segments, Segment{Sequence: seq, File: name})
	}
	seg := &m.Segments[len(m.Segments)-1]
	off := seg.Bytes
	id := eventID(topology, seg.File, off, line)
	b, _ := json.Marshal(id)
	doc["event_id"] = b
	encoded, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	line = string(encoded)
	if !w.measured {
		w.used, err = archiveBytes(filepath.Join(w.base, "observations"))
		if err != nil {
			return err
		}
		w.measured = true
	}
	if int64(len(line)+1) > w.totalLimit-w.used {
		return fmt.Errorf("observation archive quota exceeded; evidence retained")
	}
	w.used += int64(len(line) + 1) // Reserve before write; failed writes may retain bytes.
	if _, err = f.WriteString(line + "\n"); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	seg.Bytes += int64(len(line) + 1)
	return save(w.base, topology, m)
}
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var failures []error
	for _, f := range w.files {
		failures = append(failures, f.Close())
	}
	w.files = map[string]*os.File{}
	return errors.Join(failures...)
}
func Load(base, topology string) (Manifest, error) {
	if !validTopology(topology) {
		return Manifest{}, fmt.Errorf("invalid topology")
	}
	b, e := readMetadata(filepath.Join(base, "observations", topology, "manifest.json"))
	if os.IsNotExist(e) {
		return Manifest{Version: 1}, nil
	}
	if e != nil {
		return Manifest{}, e
	}
	var m Manifest
	if e = json.Unmarshal(b, &m); e != nil {
		return Manifest{}, e
	}
	if m.Version != 1 {
		return Manifest{}, fmt.Errorf("unsupported manifest version")
	}
	for i, s := range m.Segments {
		if s.Sequence == 0 || s.Bytes < 0 || s.File != fmt.Sprintf("events-%020d.jsonl", s.Sequence) {
			return Manifest{}, fmt.Errorf("invalid segment")
		}
		if i > 0 && m.Segments[i-1].Sequence >= s.Sequence {
			return Manifest{}, fmt.Errorf("segments out of order")
		}
	}
	return m, nil
}
func Read(base, topology string, s Segment, offset, max int64) ([]Record, error) {
	if !validTopology(topology) || s.File != filepath.Base(s.File) || offset < 0 || max <= 0 || offset > s.Bytes {
		return nil, fmt.Errorf("invalid offset")
	}
	p := filepath.Join(base, "observations", topology, s.File)
	st, e := os.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("segment is not a regular file")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return nil, e
	}
	r := bufio.NewReader(io.LimitReader(f, s.Bytes-offset))
	out := []Record{}
	pos := offset
	for pos < s.Bytes {
		line, e := readLine(r)
		if e == io.EOF {
			return nil, fmt.Errorf("partial committed segment")
		}
		if e != nil {
			return nil, e
		}
		if pos+int64(len(line)) > s.Bytes {
			return nil, fmt.Errorf("record exceeds committed watermark")
		}
		text := strings.TrimSuffix(line, "\n")
		var doc map[string]json.RawMessage
		if json.Unmarshal([]byte(text), &doc) != nil {
			return nil, fmt.Errorf("invalid archived json")
		}
		raw := doc["event_id"]
		var id string
		if len(raw) > 0 {
			json.Unmarshal(raw, &id)
		}
		if id == "" {
			id = eventID(topology, s.File, pos, text)
		}
		out = append(out, Record{ID: id, Line: text, Offset: pos})
		pos += int64(len(line))
		if pos-offset >= max {
			break
		}
	}
	return out, nil
}
func eventID(topology, segment string, offset int64, line string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s", topology, segment, offset, line)
	return hex.EncodeToString(h.Sum(nil))
}
func save(base, topology string, m Manifest) error {
	dir := filepath.Join(base, "observations", topology)
	b, _ := json.Marshal(m)
	if len(b) > 16<<20 {
		return fmt.Errorf("archive manifest exceeds 16 MiB; evidence retained")
	}
	f, e := os.CreateTemp(dir, ".manifest-")
	if e != nil {
		return e
	}
	n := f.Name()
	defer os.Remove(n)
	if _, e = f.Write(append(b, '\n')); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(n, filepath.Join(dir, "manifest.json")); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e == nil {
		e = d.Sync()
		d.Close()
	}
	return e
}
func mkdirSync(p string) error {
	st, e := os.Lstat(p)
	if e == nil {
		if !st.IsDir() {
			return fmt.Errorf("archive path is not a directory")
		}
		return nil
	}
	if !os.IsNotExist(e) {
		return e
	}
	parent := filepath.Dir(p)
	if e = mkdirSync(parent); e != nil {
		return e
	}
	if e = os.Mkdir(p, 0700); e != nil && !os.IsExist(e) {
		return e
	}
	d, e := os.Open(parent)
	if e == nil {
		e = d.Sync()
		d.Close()
	}
	return e
}
func validTopology(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\")
}
func readLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, e := r.ReadSlice('\n')
		if len(line)+len(part) > 64<<20 {
			return "", fmt.Errorf("event exceeds 64 MiB")
		}
		line = append(line, part...)
		if e == bufio.ErrBufferFull {
			continue
		}
		return string(line), e
	}
}

// Bound a corrupt manifest before allocation. Exceeding the metadata budget
// stops consumption; evidence is retained and rotation is an operator concern.
func readMetadata(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 16<<20+1))
	if e != nil {
		return nil, e
	}
	if len(b) > 16<<20 {
		return nil, fmt.Errorf("archive manifest exceeds 16 MiB")
	}
	return b, nil
}

// Configure before capture begins. Only the collector owns JSONL mutations.
func (w *Writer) SetTotalLimit(limit int64) { w.mu.Lock(); defer w.mu.Unlock(); w.totalLimit = limit }
func archiveBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive contains symlink")
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("archive contains non-regular JSONL")
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func (w *Writer) Usage() (int64, int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.used, w.totalLimit
}
