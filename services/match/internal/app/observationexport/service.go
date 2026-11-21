// Package observationexport streams an immutable committed archive prefix.
// The caller must authorize and derive topology from the current assignment.
package observationexport

import (
	"context"
	"errors"
)

var ErrNotCaptured = errors.New("archive not captured")
var ErrUnsupported = errors.New("archive has no supported manifest")
var ErrChanged = errors.New("archive snapshot changed")

type Snapshot struct {
	Extend       bool   `json:"-"`
	TailSequence uint64 `json:"tail_sequence"`
	TailBytes    int64  `json:"tail_bytes"`
	PrefixDigest string `json:"prefix_digest"`
}
type Position struct {
	Sequence uint64 `json:"sequence"`
	Offset   int64  `json:"offset"`
}
type Record struct {
	EventID  string
	Sequence uint64
	Offset   int64
	JSON     []byte
	Next     Position
}
type Stream interface {
	Snapshot() Snapshot
	Next(context.Context) (Record, error)
	Close() error
}
type Reader interface {
	Open(context.Context, string, *Snapshot, Position) (Stream, error)
}
type Service struct{ reader Reader }

func New(reader Reader) *Service { return &Service{reader: reader} }
func (s *Service) Open(ctx context.Context, topology string, snapshot *Snapshot, position Position) (Stream, error) {
	if s == nil || s.reader == nil {
		return nil, ErrNotCaptured
	}
	return s.reader.Open(ctx, topology, snapshot, position)
}

type Budget struct{ Bytes, Records int }

func (b *Budget) Accept(size int) bool {
	if size < 0 || size > 64<<20 || b.Records >= 4096 || b.Records > 0 && b.Bytes+size > 8<<20 {
		return false
	}
	b.Bytes += size
	b.Records++
	return true
}
