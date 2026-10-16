package observationarchive

import (
	"strings"
	"testing"
)

func objectFixture() RemoteObject {
	return RemoteObject{Segment: RemoteSegment{Instance: "instance-a", Topology: "cf-a", Sequence: 1, LogicalSHA256: strings.Repeat("a", 64)}, Kind: RemoteData, Bytes: 12, SHA256: strings.Repeat("b", 64)}
}
func TestRemoteKeysSeparateIdentityAndPhysicalRepresentation(t *testing.T) {
	original := objectFixture()
	key, err := original.Key()
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*RemoteObject){
		func(o *RemoteObject) { o.Segment.Instance = "instance-b" }, func(o *RemoteObject) { o.Segment.Topology = "cf-b" }, func(o *RemoteObject) { o.Segment.Sequence = 2 }, func(o *RemoteObject) { o.Kind = RemoteIndex }, func(o *RemoteObject) { o.Kind = RemoteSeal }, func(o *RemoteObject) { o.SHA256 = strings.Repeat("c", 64) }, func(o *RemoteObject) { o.Segment.LogicalSHA256 = strings.Repeat("d", 64) },
	} {
		changed := original
		mutate(&changed)
		other, err := changed.Key()
		if err != nil || other == key {
			t.Fatalf("key collision: %q %v", other, err)
		}
	}
}
func TestRemoteContractRejectsInvalidDescriptorsAndRanges(t *testing.T) {
	for _, mutate := range []func(*RemoteObject){func(o *RemoteObject) { o.Segment.Instance = "../outside" }, func(o *RemoteObject) { o.Segment.Topology = "../outside" }, func(o *RemoteObject) { o.Segment.Sequence = 0 }, func(o *RemoteObject) { o.Kind = "unknown" }, func(o *RemoteObject) { o.Bytes = 0 }, func(o *RemoteObject) { o.SHA256 = "etag" }, func(o *RemoteObject) { o.Segment.LogicalSHA256 = "" }} {
		o := objectFixture()
		mutate(&o)
		if _, err := o.Key(); err == nil {
			t.Fatal("invalid object accepted")
		}
	}
	for _, r := range []ByteRange{{Offset: -1, Length: 1}, {Offset: 0, Length: 0}, {Offset: 11, Length: 2}, {Offset: 1 << 62, Length: 1 << 62}} {
		if err := r.Validate(12); err == nil {
			t.Fatal("invalid range accepted", r)
		}
	}
	if err := (ByteRange{Offset: 10, Length: 2}).Validate(12); err != nil {
		t.Fatal(err)
	}
}
