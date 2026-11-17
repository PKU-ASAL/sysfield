package observationlink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
)

const token = "0123456789abcdef0123456789abcdef"

// memoryReader is a canonical archive of one topology held in memory. Offsets
// are record indexes, which is enough to exercise positions and snapshots.
type memoryReader struct {
	lines    [][]byte
	snapshot observationexport.Snapshot
	openErr  error
	failAt   int // Next fails once this many records were served; 0 disables
	opened   []observationexport.Position
	pinned   []*observationexport.Snapshot
}

func (m *memoryReader) Open(_ context.Context, topology string, snapshot *observationexport.Snapshot, position observationexport.Position) (observationexport.Stream, error) {
	if m.openErr != nil {
		return nil, m.openErr
	}
	if topology != "cf-lab-g0" {
		return nil, observationexport.ErrNotCaptured
	}
	if snapshot != nil && *snapshot != m.snapshot {
		return nil, observationexport.ErrChanged
	}
	m.opened, m.pinned = append(m.opened, position), append(m.pinned, snapshot)
	return &memoryStream{reader: m, index: int(position.Offset)}, nil
}

type memoryStream struct {
	reader *memoryReader
	index  int
	served int
}

func (s *memoryStream) Snapshot() observationexport.Snapshot { return s.reader.snapshot }
func (s *memoryStream) Close() error                         { return nil }
func (s *memoryStream) Next(context.Context) (observationexport.Record, error) {
	if s.reader.failAt > 0 && s.served == s.reader.failAt {
		return observationexport.Record{}, errors.New("segment truncated")
	}
	if s.index >= len(s.reader.lines) {
		return observationexport.Record{}, io.EOF
	}
	line := s.reader.lines[s.index]
	record := observationexport.Record{EventID: "event-" + string(rune('a'+s.index)), Sequence: 1, Offset: int64(s.index),
		JSON: line, Next: observationexport.Position{Sequence: 1, Offset: int64(s.index + 1)}}
	s.index++
	s.served++
	return record, nil
}

func archive(lines ...string) *memoryReader {
	m := &memoryReader{snapshot: observationexport.Snapshot{TailSequence: 1, TailBytes: int64(len(lines)), PrefixDigest: "digest"}}
	for _, line := range lines {
		m.lines = append(m.lines, []byte(line))
	}
	return m
}

func serve(t *testing.T, reader observationexport.Reader, limit int) *Client {
	t.Helper()
	handler, err := NewHandler(reader, token)
	if err != nil {
		t.Fatal(err)
	}
	handler.recordLimit = limit
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, token, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func drain(t *testing.T, stream observationexport.Stream) ([]observationexport.Record, error) {
	t.Helper()
	var records []observationexport.Record
	for {
		record, err := stream.Next(context.Background())
		if errors.Is(err, io.EOF) {
			return records, nil
		}
		if err != nil {
			return records, err
		}
		records = append(records, record)
	}
}

func TestRemoteArchiveIsReadRecordForRecordWithExactBytes(t *testing.T) {
	// Whitespace and characters a JSON re-encoder would alter must survive: the
	// exported line is evidence and its digest is taken over these bytes.
	lines := []string{`{"a": 1,  "html":"<b>&</b>"}`, `{"b":"éé"}`, `{ "c" : [ 1 , 2 ] }`}
	local := archive(lines...)
	stream, err := serve(t, local, 0).Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if stream.Snapshot() != local.snapshot {
		t.Fatalf("snapshot %+v", stream.Snapshot())
	}
	records, err := drain(t, stream)
	if err != nil || len(records) != 3 {
		t.Fatalf("records=%d err=%v", len(records), err)
	}
	for i, record := range records {
		if string(record.JSON) != lines[i] || record.Offset != int64(i) || record.Next.Offset != int64(i+1) || record.EventID == "" {
			t.Fatalf("record %d altered: %+v %q", i, record, record.JSON)
		}
	}
}

func TestReadResumesFromAPositionWithinThePinnedSnapshot(t *testing.T) {
	local := archive("{}", "{}", "{}", "{}")
	pinned := local.snapshot
	stream, err := serve(t, local, 0).Open(context.Background(), "cf-lab-g0", &pinned, observationexport.Position{Sequence: 1, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	records, err := drain(t, stream)
	if err != nil || len(records) != 2 || records[0].Offset != 2 {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	if local.pinned[0] == nil || *local.pinned[0] != pinned {
		t.Fatal("the worker did not receive the pinned snapshot")
	}
}

func TestLongArchiveSpansSeveralResponsesUnderOneSnapshot(t *testing.T) {
	local := archive("{}", "{}", "{}", "{}", "{}")
	stream, err := serve(t, local, 2).Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
	if err != nil {
		t.Fatal(err)
	}
	records, err := drain(t, stream)
	if err != nil || len(records) != 5 {
		t.Fatalf("records=%d err=%v", len(records), err)
	}
	if len(local.opened) != 3 || local.opened[1].Offset != 2 || local.opened[2].Offset != 4 {
		t.Fatalf("continuations %+v", local.opened)
	}
	// Every continuation is bound to the snapshot the first response reported.
	for _, pinned := range local.pinned[1:] {
		if pinned == nil || *pinned != local.snapshot {
			t.Fatal("continuation was not pinned to the first snapshot")
		}
	}
}

func TestArchiveErrorsKeepTheirMeaningAcrossTheLink(t *testing.T) {
	for name, want := range map[string]error{"not captured": observationexport.ErrNotCaptured,
		"unsupported": observationexport.ErrUnsupported, "changed": observationexport.ErrChanged} {
		local := archive("{}")
		local.openErr = want
		_, err := serve(t, local, 0).Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
		if !errors.Is(err, want) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
	local := archive("{}")
	local.openErr = errors.New("disk failure with /private/path")
	_, err := serve(t, local, 0).Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
	if err == nil || errors.Is(err, observationexport.ErrNotCaptured) || strings.Contains(err.Error(), "/private/path") {
		t.Fatalf("internal failure must stay an opaque error, got %v", err)
	}
}

func TestInterruptedStreamIsAnErrorNotTheEndOfTheArchive(t *testing.T) {
	local := archive("{}", "{}", "{}")
	local.failAt = 2
	stream, err := serve(t, local, 0).Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
	if err != nil {
		t.Fatal(err)
	}
	records, err := drain(t, stream)
	if err == nil {
		t.Fatalf("a truncated archive was reported as complete after %d records", len(records))
	}
}

func TestWorkerRejectsCallersWithoutItsToken(t *testing.T) {
	handler, _ := NewHandler(archive("{}"), token)
	for name, header := range map[string]string{"missing": "", "wrong": "Bearer " + strings.Repeat("x", 32), "prefix": "Bearer " + token[:31]} {
		request := httptest.NewRequest(http.MethodGet, "/v1/archives/cf-lab-g0/records", nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized || recorder.Body.Len() > 64 {
			t.Fatalf("%s: %d %q", name, recorder.Code, recorder.Body.String())
		}
	}
}

func TestWorkerServesReadsOnly(t *testing.T) {
	handler, _ := NewHandler(archive("{}"), token)
	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPut} {
		request := httptest.NewRequest(method, "/v1/archives/cf-lab-g0/records", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d", method, recorder.Code)
		}
	}
}

func TestLinkRequiresAStrongTokenAndAPlainURL(t *testing.T) {
	if _, err := NewHandler(archive(), "short"); err == nil {
		t.Fatal("weak token accepted by the worker")
	}
	for _, bad := range []string{"", "ftp://w:1", "http://user:pw@w:1", "http://w:1/?x=1", "http://w:1/path"} {
		if _, err := NewClient(bad, token, nil); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := NewClient("http://worker:39883", "short", nil); err == nil {
		t.Fatal("weak token accepted by the client")
	}
}

func TestClientNeverFollowsRedirectsWithItsToken(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { leaked = r.Header.Get("Authorization") }))
	defer other.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	client, err := NewClient(redirecting.URL, token, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{}); err == nil || leaked != "" {
		t.Fatalf("redirect followed: err=%v leaked=%q", err, leaked)
	}
}
