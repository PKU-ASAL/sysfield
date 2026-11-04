package observationarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
	"time"
)

// This small fake exercises caller expectations; it is not a provider adapter
// or evidence that a real S3 deployment has passed the remote contract.
type memoryRemote struct{ objects map[string][]byte }

var _ RemoteEvidenceStore = (*memoryRemote)(nil)

func (f *memoryRemote) PutVerified(ctx context.Context, o RemoteObject, body io.Reader) (VerifiedRemoteObject, error) {
	if ctx.Err() != nil {
		return VerifiedRemoteObject{}, ctx.Err()
	}
	key, err := o.Key()
	if err != nil {
		return VerifiedRemoteObject{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(body, o.Bytes))
	if err != nil {
		return VerifiedRemoteObject{}, err
	}
	var extra [1]byte
	n, e := io.ReadFull(body, extra[:])
	if n != 0 || e != io.EOF {
		return VerifiedRemoteObject{}, ErrRemoteMismatch
	}
	hash := sha256.Sum256(raw)
	if int64(len(raw)) != o.Bytes || hex.EncodeToString(hash[:]) != o.SHA256 {
		return VerifiedRemoteObject{}, ErrRemoteMismatch
	}
	if old, ok := f.objects[key]; ok && !bytes.Equal(old, raw) {
		return VerifiedRemoteObject{}, ErrRemoteChanged
	}
	f.objects[key] = raw
	return f.Verify(ctx, o)
}
func (f *memoryRemote) Verify(ctx context.Context, o RemoteObject) (VerifiedRemoteObject, error) {
	if ctx.Err() != nil {
		return VerifiedRemoteObject{}, ctx.Err()
	}
	key, err := o.Key()
	if err != nil {
		return VerifiedRemoteObject{}, err
	}
	raw, ok := f.objects[key]
	if !ok {
		return VerifiedRemoteObject{}, ErrRemoteMissing
	}
	hash := sha256.Sum256(raw)
	revision := hex.EncodeToString(hash[:])
	if int64(len(raw)) != o.Bytes || revision != o.SHA256 {
		return VerifiedRemoteObject{}, ErrRemoteMismatch
	}
	return VerifiedRemoteObject{Object: o, Revision: revision, VerifiedAt: time.Now().UTC()}, nil
}
func (f *memoryRemote) OpenRange(ctx context.Context, verified VerifiedRemoteObject, r ByteRange) (io.ReadCloser, error) {
	if verified.Revision == "" || verified.VerifiedAt.IsZero() {
		return nil, ErrInvalid
	}
	if err := r.Validate(verified.Object.Bytes); err != nil {
		return nil, err
	}
	current, err := f.Verify(ctx, verified.Object)
	if err != nil {
		return nil, err
	}
	if current.Revision != verified.Revision || verified.VerifiedAt.IsZero() {
		return nil, ErrRemoteChanged
	}
	key, _ := verified.Object.Key()
	raw := f.objects[key]
	return io.NopCloser(bytes.NewReader(raw[r.Offset : r.Offset+r.Length])), nil
}
func TestRemotePortFakeVerifiedRetryRangeAndFailures(t *testing.T) {
	f := &memoryRemote{objects: map[string][]byte{}}
	o := objectFixture()
	raw := []byte("physical data")
	hash := sha256.Sum256(raw)
	o.Bytes = int64(len(raw))
	o.SHA256 = hex.EncodeToString(hash[:])
	receipt, err := f.PutVerified(t.Context(), o, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.PutVerified(t.Context(), o, bytes.NewReader(raw))
	if err != nil || receipt.Revision != again.Revision {
		t.Fatal("idempotent upload failed", err)
	}
	body, err := f.OpenRange(t.Context(), receipt, ByteRange{Offset: 2, Length: 4})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(body)
	body.Close()
	if err != nil || !bytes.Equal(got, raw[2:6]) {
		t.Fatal("range mismatch", err)
	}
	for _, bad := range [][]byte{raw[:3], append(append([]byte{}, raw...), 0), bytes.Repeat([]byte{'x'}, len(raw))} {
		if _, err = f.PutVerified(t.Context(), o, bytes.NewReader(bad)); err != ErrRemoteMismatch {
			t.Fatal("bad physical bytes accepted", err)
		}
	}
	changed := receipt
	changed.Revision = "other"
	if _, err = f.OpenRange(t.Context(), changed, ByteRange{Offset: 0, Length: 1}); err != ErrRemoteChanged {
		t.Fatal(err)
	}
	key, _ := o.Key()
	delete(f.objects, key)
	if _, err = f.Verify(t.Context(), o); err != ErrRemoteMissing {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = f.PutVerified(ctx, o, bytes.NewReader(raw)); err != context.Canceled {
		t.Fatal(err)
	}
}
