package main

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"github.com/stretchr/testify/require"
	"io"
	"testing"
)

type exportTestReader struct{}
type exportTestStream struct {
	done     bool
	snapshot observationexport.Snapshot
}

func (exportTestReader) Open(context.Context, string, *observationexport.Snapshot, observationexport.Position) (observationexport.Stream, error) {
	return &exportTestStream{snapshot: observationexport.Snapshot{TailSequence: 1, TailBytes: 10, PrefixDigest: "0123456789012345678901234567890123456789012345678901234567890123"}}, nil
}
func (s *exportTestStream) Snapshot() observationexport.Snapshot { return s.snapshot }
func (s *exportTestStream) Close() error                         { return nil }
func (s *exportTestStream) Next(context.Context) (observationexport.Record, error) {
	if s.done {
		return observationexport.Record{}, io.EOF
	}
	s.done = true
	return observationexport.Record{EventID: "e", Sequence: 1, Offset: 0, Next: observationexport.Position{Sequence: 1, Offset: 10}, JSON: json.RawMessage(`{"n":1}`)}, nil
}
func TestExportServiceRecordAndCheckpointContract(t *testing.T) {
	service := observationexport.New(exportTestReader{})
	stream, e := service.Open(t.Context(), "cf-test", nil, observationexport.Position{})
	require.NoError(t, e)
	defer stream.Close()
	record, e := stream.Next(t.Context())
	require.NoError(t, e)
	require.Equal(t, "e", record.EventID)
	_, e = stream.Next(t.Context())
	require.ErrorIs(t, e, io.EOF)
	require.Equal(t, uint64(1), stream.Snapshot().TailSequence)
}
