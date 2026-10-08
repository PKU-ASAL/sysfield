package main

import (
	"context"
	"encoding/json"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/observationexport"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"io"
	"net/http/httptest"
	"testing"
)

type fakeExportReader struct{}
type fakeExportStream struct {
	done bool
	snap observationexport.Snapshot
}

func (f fakeExportReader) Open(context.Context, string, *observationexport.Snapshot, observationexport.Position) (observationexport.Stream, error) {
	return &fakeExportStream{snap: observationexport.Snapshot{TailSequence: 1, TailBytes: 10, PrefixDigest: "0123456789012345678901234567890123456789012345678901234567890123"}}, nil
}
func (f *fakeExportStream) Snapshot() observationexport.Snapshot { return f.snap }
func (f *fakeExportStream) Close() error                         { return nil }
func (f *fakeExportStream) Next(context.Context) (observationexport.Record, error) {
	if f.done {
		return observationexport.Record{}, io.EOF
	}
	f.done = true
	return observationexport.Record{EventID: "e", Sequence: 1, Offset: 0, Next: observationexport.Position{Sequence: 1, Offset: 10}, JSON: json.RawMessage(`{"n":1}`)}, nil
}
func TestExportEmitsCheckpointOnlyAfterEOF(t *testing.T) {
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://unused", "")
	h.(*handler).exportService = observationexport.New(fakeExportReader{})
	r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/export", "campaign-1/team-a")
	require.Equal(t, 200, r.Code)
	require.Contains(t, r.Body.String(), `"complete":true`)
}
