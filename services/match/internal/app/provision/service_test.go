package provision

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"github.com/stretchr/testify/require"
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
	s := NewWithReceipt(m, func(context.Context, string) (int64, time.Time, error) {
		return version, time.Now().Add(time.Hour), nil
	}, func(context.Context, string) (Package, Receipt, error) {
		builds++
		return Package{WireGuardConfig: "key"}, Receipt{}, nil
	})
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

func TestStoreTokenAttachesToPreparedPackageWithoutRebuilding(t *testing.T) {
	m := &memory{}
	builds := 0
	s := NewWithReceipt(m, func(context.Context, string) (int64, time.Time, error) {
		return 1, time.Now().Add(time.Hour), nil
	}, func(context.Context, string) (Package, Receipt, error) {
		builds++
		return Package{WireGuardConfig: "key"}, Receipt{}, nil
	})
	first, err := s.Ensure(t.Context(), "a")
	require.NoError(t, err)
	require.Empty(t, first.AccessToken)
	require.Equal(t, 1, builds)

	got, stored, err := s.StoreToken(t.Context(), "a", "cf_new")
	require.NoError(t, err)
	require.True(t, stored)
	require.Equal(t, "cf_new", got.AccessToken)
	require.Equal(t, "key", got.WireGuardConfig)
	require.Equal(t, 1, builds, "attaching a token must not mint another profile")

	again, stored, err := s.StoreToken(t.Context(), "a", "cf_other")
	require.NoError(t, err)
	require.False(t, stored)
	require.Equal(t, "cf_new", again.AccessToken)
}

func TestProvisionCleansGrantWhenVersionChanges(t *testing.T) {
	m := &memory{}
	version := int64(1)
	cleaned := false
	s := NewWithReceipt(m, func(context.Context, string) (int64, time.Time, error) {
		return version, time.Now().Add(time.Hour), nil
	}, func(context.Context, string) (Package, Receipt, error) {
		version++
		return Package{WireGuardConfig: "stale"}, Receipt{Compensate: func(context.Context) error { cleaned = true; return nil }}, nil
	})
	_, err := s.Ensure(t.Context(), "a")
	require.ErrorIs(t, err, ErrNotPrepared)
	require.True(t, cleaned)
	require.False(t, m.saved)
}

func TestReceiptCompensatesOnlyCreatedPeerInsideScope(t *testing.T) {
	failure := errors.New("save failed")
	repo := &failingRepository{err: failure}
	var cleaned []string
	service := NewWithReceipt(repo, func(context.Context, string) (int64, time.Time, error) { return 1, time.Now().Add(time.Hour), nil }, func(ctx context.Context, id string) (Package, Receipt, error) {
		return Package{}, Receipt{Compensate: func(ctx context.Context) error {
			require.NoError(t, ctx.Err())
			_, ok := ctx.Deadline()
			require.True(t, ok)
			cleaned = append(cleaned, "peer-created")
			return nil
		}}, nil
	}).CoordinateWith(coordination.NewKeyed())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := service.Ensure(ctx, "assignment")
	require.ErrorIs(t, err, failure)
	require.Equal(t, []string{"peer-created"}, cleaned)
}

type failingRepository struct{ err error }

func (r *failingRepository) ReadPackage(context.Context, string) (Record, error) {
	return Record{}, ErrNotPrepared
}
func (r *failingRepository) SavePackage(context.Context, string, Record) error { return r.err }
