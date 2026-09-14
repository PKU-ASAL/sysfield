package provision

import (
	"context"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

type memory struct {
	r     Record
	saved bool
}

func (m *memory) ReadPackage(context.Context, string) (Record, error) {
	if !m.saved {
		return Record{}, ErrNotPrepared
	}
	return m.r, nil
}
func (m *memory) SavePackage(_ context.Context, _ string, r Record) error {
	m.r = r
	m.saved = true
	return nil
}
func TestReadIsPureAndProvisionReusesResult(t *testing.T) {
	m := &memory{}
	version := int64(1)
	builds := 0
	s := New(m, func(context.Context, string) (int64, time.Time, error) {
		return version, time.Now().Add(time.Hour), nil
	}, func(context.Context, string) (Package, error) { builds++; return Package{WireGuardConfig: "key"}, nil })
	_, err := s.Read(t.Context(), "a")
	require.ErrorIs(t, err, ErrNotPrepared)
	require.Zero(t, builds)
	_, err = s.Ensure(t.Context(), "a")
	require.NoError(t, err)
	_, err = s.Read(t.Context(), "a")
	require.NoError(t, err)
	_, err = s.Ensure(t.Context(), "a")
	require.NoError(t, err)
	require.Equal(t, 1, builds)
	version++
	_, err = s.Read(t.Context(), "a")
	require.ErrorIs(t, err, ErrNotPrepared)
	_, err = s.Ensure(t.Context(), "a")
	require.NoError(t, err)
	require.Equal(t, 2, builds)
}

func TestProvisionCleansGrantWhenVersionChanges(t *testing.T) {
	m := &memory{}
	version := int64(1)
	cleaned := false
	s := New(m, func(context.Context, string) (int64, time.Time, error) {
		return version, time.Now().Add(time.Hour), nil
	}, func(context.Context, string) (Package, error) {
		version++
		return Package{WireGuardConfig: "stale"}, nil
	}).Coordinate(&sync.Mutex{}, func(context.Context, string) error { cleaned = true; return nil })
	_, err := s.Ensure(t.Context(), "a")
	require.ErrorIs(t, err, ErrNotPrepared)
	require.True(t, cleaned)
	require.False(t, m.saved)
}
