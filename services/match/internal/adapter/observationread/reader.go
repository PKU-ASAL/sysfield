// Package observationread resolves verified physical representations while
// retaining the canonical manifest's logical identity and byte boundaries.
package observationread

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
)

type ReadCloserAt interface {
	io.ReaderAt
	io.Closer
}
type Resolver struct{ CompressedRoot string }
type bounded struct {
	io.ReaderAt
	closer io.Closer
}

func (b *bounded) Close() error { return b.closer.Close() }
func (r Resolver) Open(ctx context.Context, root *os.Root, topology string, segment archive.Segment) (ReadCloserAt, error) {
	return r.open(ctx, root, topology, segment, true)
}

// Check is an extent/publication check, not proof of content integrity.
func (r Resolver) Check(ctx context.Context, root *os.Root, topology string, segment archive.Segment) error {
	_, err := r.open(ctx, root, topology, segment, false)
	return err
}
func (r Resolver) open(ctx context.Context, root *os.Root, topology string, segment archive.Segment, verify bool) (ReadCloserAt, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if topology == "" || topology == "." || topology == ".." || strings.ContainsAny(topology, "/\\") || segment.Sequence == 0 || segment.Bytes < 0 || segment.File != fmt.Sprintf("events-%020d.jsonl", segment.Sequence) {
		return nil, errors.New("invalid logical identity")
	}
	if r.CompressedRoot != "" {
		seal, err := archive.LoadSeal(root, topology, segment.Sequence)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil {
			if seal.Bytes < segment.Bytes {
				return nil, errors.New("seal shorter than committed snapshot")
			}
			store, e := os.OpenRoot(r.CompressedRoot)
			if e != nil && !os.IsNotExist(e) {
				return nil, e
			}
			if e == nil {
				defer store.Close()
				info, e := store.Lstat(topology)
				if e != nil && !os.IsNotExist(e) {
					return nil, e
				}
				if e == nil {
					if !info.IsDir() {
						return nil, errors.New("representation topology is not a directory")
					}
					dir, e := store.OpenRoot(topology)
					if e != nil {
						return nil, e
					}
					defer dir.Close()
					// The index is the publication marker. Missing data after its publication
					// is an integrity error, not permission to downgrade to another copy.
					meta := fmt.Sprintf("events-%020d-%s.zst.json", seal.Sequence, seal.SHA256)
					_, e = dir.Lstat(meta)
					if e != nil && !os.IsNotExist(e) {
						return nil, e
					}
					if e == nil {
						if !verify {
							return nil, observationcompression.Check(dir, seal)
						}
						compressed, e := observationcompression.Open(ctx, dir, seal)
						if e != nil {
							return nil, e
						}
						return &bounded{ReaderAt: io.NewSectionReader(compressed, 0, segment.Bytes), closer: compressed}, nil
					}
				}
			}
		}
	}
	if !verify {
		info, err := root.Lstat(segment.File)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() < segment.Bytes {
			return nil, errors.New("invalid committed extent")
		}
		seal, err := archive.LoadSeal(root, topology, segment.Sequence)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil && (seal.Bytes < segment.Bytes || seal.Bytes != info.Size()) {
			return nil, errors.New("seal extent mismatch")
		}
		return nil, nil
	}
	return archive.OpenLogicalSegment(root, topology, segment)
}

// ReadRecords keeps byte-offset checkpoint semantics for process consumers.
func (r Resolver) ReadRecords(ctx context.Context, root *os.Root, topology string, segment archive.Segment, offset, budget int64) ([]archive.Record, error) {
	if offset < 0 || offset > segment.Bytes || budget <= 0 {
		return nil, errors.New("invalid logical offset")
	}
	if offset == segment.Bytes {
		if err := r.Check(ctx, root, topology, segment); err != nil {
			return nil, err
		}
		return []archive.Record{}, nil
	}
	file, err := r.Open(ctx, root, topology, segment)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if offset > 0 {
		var last [1]byte
		if _, err = file.ReadAt(last[:], offset-1); err != nil || last[0] != '\n' {
			return nil, errors.New("offset is not a record boundary")
		}
	}
	reader := bufio.NewReader(io.NewSectionReader(file, offset, segment.Bytes-offset))
	result := []archive.Record{}
	pos := offset
	for pos < segment.Bytes {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line, e := archive.ReadLine(reader)
		if e != nil {
			return nil, e
		}
		var event struct {
			ID string `json:"event_id"`
		}
		if json.Unmarshal([]byte(line), &event) != nil || event.ID == "" {
			return nil, errors.New("invalid archived record")
		}
		result = append(result, archive.Record{ID: event.ID, Line: strings.TrimSuffix(line, "\n"), Offset: pos})
		pos += int64(len(line))
		if pos-offset >= budget {
			break
		}
	}
	return result, nil
}
