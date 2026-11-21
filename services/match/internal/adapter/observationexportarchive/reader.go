package observationexportarchive

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationread"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type ExportReader struct {
	base     string
	resolver observationread.Resolver
}

func NewReader(base string) *ExportReader { return &ExportReader{base: base} }
func (e *ExportReader) WithCompressedRoot(root string) *ExportReader {
	e.resolver.CompressedRoot = root
	return e
}

type exportStream struct {
	root     *os.Root
	topology string
	snapshot observationexport.Snapshot
	segments []observationarchive.Segment
	index    int
	offset   int64
	file     observationread.ReadCloserAt
	resolver observationread.Resolver
	reader   *bufio.Reader
}

func (e *ExportReader) Open(ctx context.Context, topology string, snapshot *observationexport.Snapshot, position observationexport.Position) (observationexport.Stream, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !validTopology(topology) {
		return nil, observationexport.ErrChanged
	}
	base, err := os.OpenRoot(filepath.Join(e.base, "observations"))
	if os.IsNotExist(err) {
		return nil, observationexport.ErrNotCaptured
	}
	if err != nil {
		return nil, err
	}
	defer base.Close()
	info, err := base.Lstat(topology)
	if os.IsNotExist(err) {
		return nil, observationexport.ErrNotCaptured
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, observationexport.ErrChanged
	}
	root, err := base.OpenRoot(topology)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			root.Close()
		}
	}()
	info, err = root.Lstat("manifest.json")
	if os.IsNotExist(err) {
		return nil, observationexport.ErrUnsupported
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, observationexport.ErrChanged
	}
	f, err := root.Open("manifest.json")
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	f.Close()
	if err != nil || len(raw) > 16<<20 {
		return nil, observationexport.ErrChanged
	}
	var manifest observationarchive.Manifest
	if json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 || len(manifest.Segments) == 0 {
		return nil, observationexport.ErrUnsupported
	}
	directory, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	err = directory.Sync()
	directory.Close()
	if err != nil {
		return nil, err
	}
	segments := []observationarchive.Segment{}
	tailFound := snapshot == nil
	var previous uint64
	for _, s := range manifest.Segments {
		if s.Sequence <= previous || s.Bytes < 0 || s.File != fmt.Sprintf("events-%020d.jsonl", s.Sequence) {
			return nil, observationexport.ErrChanged
		}
		previous = s.Sequence
		if snapshot != nil && !snapshot.Extend && s.Sequence > snapshot.TailSequence {
			continue
		}
		if snapshot != nil && s.Sequence == snapshot.TailSequence {
			if s.Bytes < snapshot.TailBytes || snapshot.TailBytes < 0 {
				return nil, observationexport.ErrChanged
			}
			pinnedTail := s
			pinnedTail.Bytes = snapshot.TailBytes
			prefix := append(segments, pinnedTail)
			if manifestSnapshot(prefix).PrefixDigest != snapshot.PrefixDigest {
				return nil, observationexport.ErrChanged
			}
			if !snapshot.Extend {
				s = pinnedTail
			}
			tailFound = true
		}
		if err := e.resolver.Check(ctx, root, topology, s); err != nil {
			return nil, err
		}

		segments = append(segments, s)
	}
	if !tailFound || len(segments) == 0 {
		return nil, observationexport.ErrChanged
	}
	actual := manifestSnapshot(segments)
	s := &exportStream{root: root, topology: topology, resolver: e.resolver, snapshot: actual, segments: segments}
	if position.Sequence != 0 {
		found := false
		for i, segment := range segments {
			if segment.Sequence == position.Sequence {
				if position.Offset < 0 || position.Offset > segment.Bytes {
					return nil, observationexport.ErrChanged
				}
				s.index = i
				s.offset = position.Offset
				found = true
				break
			}
		}
		if !found {
			return nil, observationexport.ErrChanged
		}
	} else if position.Offset != 0 {
		return nil, observationexport.ErrChanged
	}
	success = true
	return s, nil
}
func manifestSnapshot(segments []observationarchive.Segment) observationexport.Snapshot {
	encoded, _ := json.Marshal(segments)
	digest := sha256.Sum256(encoded)
	tail := segments[len(segments)-1]
	return observationexport.Snapshot{TailSequence: tail.Sequence, TailBytes: tail.Bytes, PrefixDigest: hex.EncodeToString(digest[:])}
}

func (s *exportStream) Snapshot() observationexport.Snapshot { return s.snapshot }
func (s *exportStream) Close() error {
	var e error
	if s.file != nil {
		e = s.file.Close()
	}
	return errors.Join(e, s.root.Close())
}
func (s *exportStream) Next(ctx context.Context) (observationexport.Record, error) {
	var result observationexport.Record
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	for s.index < len(s.segments) {
		segment := s.segments[s.index]
		if s.offset == segment.Bytes {
			if s.file != nil {
				s.file.Close()
				s.file = nil
			}
			s.index++
			s.offset = 0
			continue
		}
		if s.file == nil {
			var e error
			s.file, e = s.resolver.Open(ctx, s.root, s.topology, segment)
			if e != nil {
				return result, e
			}
			if s.offset > 0 {
				var prev [1]byte
				if _, e = s.file.ReadAt(prev[:], s.offset-1); e != nil || prev[0] != '\n' {
					return result, observationexport.ErrChanged
				}
			}
			s.reader = bufio.NewReader(io.NewSectionReader(s.file, s.offset, segment.Bytes-s.offset))
		}
		line, e := observationarchive.ReadLine(s.reader)
		if e != nil || len(line) == 0 || line[len(line)-1] != '\n' || int64(len(line)) > segment.Bytes-s.offset {
			return result, observationexport.ErrChanged
		}
		raw := []byte(line[:len(line)-1])
		var event struct {
			ID string `json:"event_id"`
		}
		if json.Unmarshal(raw, &event) != nil || event.ID == "" {
			return result, observationexport.ErrChanged
		}
		result = observationexport.Record{EventID: event.ID, Sequence: segment.Sequence, Offset: s.offset, JSON: raw, Next: observationexport.Position{Sequence: segment.Sequence, Offset: s.offset + int64(len(line))}}
		s.offset = result.Next.Offset
		return result, nil
	}
	return result, io.EOF
}

func validTopology(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\")
}
