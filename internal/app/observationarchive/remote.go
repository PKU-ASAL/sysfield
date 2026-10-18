package observationarchive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Adapters wrap these categories with %w so callers use errors.Is. A failed
// digest check is ErrRemoteMismatch; a failed revision precondition is
// ErrRemoteChanged. Either may report a replaced/corrupt object depending on
// which check establishes failure first. Cancellation preserves ctx.Err().
var (
	ErrRemoteMissing     = errors.New("remote evidence object missing")
	ErrRemoteMismatch    = errors.New("remote evidence integrity mismatch")
	ErrRemoteChanged     = errors.New("remote evidence revision changed")
	ErrRemoteUnavailable = errors.New("remote evidence unavailable")
)

type RemoteObjectKind string

const (
	RemoteData  RemoteObjectKind = "zstd-frames-v1"
	RemoteIndex RemoteObjectKind = "zstd-index-v1"
	RemoteSeal  RemoteObjectKind = "segment-seal-v1"
)

// RemoteSegment is supplied from trusted instance/catalog state. Topology is
// an opaque storage identity, never a source of team or Match authorization.
type RemoteSegment struct {
	Instance      string
	Topology      string
	Sequence      uint64
	LogicalSHA256 string
}

// RemoteObject describes exact physical bytes, including index/seal JSON. Its
// SHA256 is distinct from Segment.LogicalSHA256 for the original JSONL bytes.
// Bucket, endpoint and credentials belong exclusively to adapter configuration.
type RemoteObject struct {
	Segment RemoteSegment
	Kind    RemoteObjectKind
	Bytes   int64
	SHA256  string
}

func validRemoteName(value string) bool {
	return value != "" && len(value) <= 255 && value != "." && value != ".." && !strings.ContainsAny(value, "/\\\x00\r\n\t") && strings.TrimSpace(value) == value
}
func validRemoteDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

// Key is deterministic and versioned. Hashing opaque names prevents path/URL
// interpretation. Different object kinds or byte digests cannot overwrite one
// another. The adapter must still reject conflicting bytes at an existing key.
func (o RemoteObject) Key() (string, error) {
	if !validRemoteName(o.Segment.Instance) || !validRemoteName(o.Segment.Topology) || o.Segment.Sequence == 0 || o.Bytes <= 0 || !validRemoteDigest(o.Segment.LogicalSHA256) || !validRemoteDigest(o.SHA256) {
		return "", ErrInvalid
	}
	switch o.Kind {
	case RemoteData, RemoteIndex, RemoteSeal:
	default:
		return "", ErrInvalid
	}
	instance := sha256.Sum256([]byte(o.Segment.Instance))
	topology := sha256.Sum256([]byte(o.Segment.Topology))
	return fmt.Sprintf("observations/v1/%x/%x/%020d/%s/%s/%s", instance, topology, o.Segment.Sequence, o.Segment.LogicalSHA256, o.Kind, o.SHA256), nil
}

// VerifiedRemoteObject is evidence for one object, not a complete archive or
// permission to reclaim local bytes. Revision is an opaque provider version or
// conditional-read token, not a checksum. Adapters must never use ETag as SHA256.
// Successful receipts require a nonempty Revision and nonzero VerifiedAt. The
// checked bytes must be bound to that revision atomically (or with conditional
// verification); checking one version then returning another is forbidden.
type VerifiedRemoteObject struct {
	Object     RemoteObject
	Revision   string
	VerifiedAt time.Time
}

// ByteRange uses physical compressed offsets. Logical cursors stay in the
// observation read layer, which maps them through the verified frame index.
type ByteRange struct{ Offset, Length int64 }

func (r ByteRange) Validate(size int64) error {
	if size <= 0 || r.Offset < 0 || r.Length <= 0 || r.Offset >= size || r.Length > size-r.Offset {
		return ErrInvalid
	}
	return nil
}

type RemoteEvidenceStore interface {
	// PutVerified consumes exactly Object.Bytes and verifies physical SHA-256.
	// It must not overwrite conflicts. Success additionally requires verification
	// of the remote bytes by read-back or authoritative provider SHA-256 support.
	// An ambiguous timeout is an error; retry uses the same descriptor/key and a
	// fresh reader at offset zero. The caller owns the supplied reader's lifetime.
	PutVerified(context.Context, RemoteObject, io.Reader) (VerifiedRemoteObject, error)
	// Verify checks the current remote object's length and content digest, never
	// merely uploader-supplied metadata or a successful HEAD status. A missing
	// object is an error and proves neither cleanup nor evidence completeness.
	Verify(context.Context, RemoteObject) (VerifiedRemoteObject, error)
	// OpenRange validates the descriptor, nonempty revision, verification timestamp
	// and range, and pins to Revision. Receipts come from trusted storage state,
	// never directly from an external request. No silent
	// redirects, full-object substitutes, short successful reads or version
	// changes are allowed. The caller closes the body, consumes exactly Length
	// bytes and checks errors before confirming any chunk; EOF alone is not proof.
	// A partial range is not a complete checksum validation: downstream readers
	// also verify the decoded frame digest against the trusted index.
	OpenRange(context.Context, VerifiedRemoteObject, ByteRange) (io.ReadCloser, error)
}

// RemoteBundle lists the minimum segment objects required for later restore:
// data, frame index and seal. A future publication transaction must verify all
// three refer to the same RemoteSegment and preserve the canonical manifest
// prefix/ownership metadata separately. Merely uploading these is not a restore
// probe and cannot advance reclaimable. No deletion or catalog-write port is
// exposed by RemoteEvidenceStore.
type RemoteBundle struct {
	Data  VerifiedRemoteObject
	Index VerifiedRemoteObject
	Seal  VerifiedRemoteObject
}
