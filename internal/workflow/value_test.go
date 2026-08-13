package workflow

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
)

type valueRepoFake struct {
	mu    sync.Mutex
	items map[string]core.GeneratedValueInstance
	fail  bool
}

func (r *valueRepoFake) EnsureGeneratedValue(_ context.Context, v core.GeneratedValueInstance) (core.GeneratedValueInstance, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return core.GeneratedValueInstance{}, false, core.ErrConflict
	}
	key := v.TupleKey()
	if got, ok := r.items[key]; ok {
		return got, false, nil
	}
	r.items[key] = v
	return v, true, nil
}
func (r *valueRepoFake) RetireGeneratedValue(_ context.Context, id string) (core.GeneratedValueInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, v := range r.items {
		if v.ID == id {
			v.State = core.GeneratedValueRetired
			r.items[key] = v
			return v, nil
		}
	}
	return core.GeneratedValueInstance{}, core.ErrNotFound
}

type secretFake struct {
	mu      sync.Mutex
	values  map[string][]byte
	deleted []string
	next    int
}

func (s *secretFake) Put(_ context.Context, _ string, v []byte) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	ref := fmt.Sprintf("secret-%d", s.next)
	s.values[ref] = append([]byte(nil), v...)
	return ref, nil
}
func (s *secretFake) Get(_ context.Context, _, ref string) ([]byte, error) {
	return append([]byte(nil), s.values[ref]...), nil
}
func (s *secretFake) Delete(_ context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, ref)
	s.deleted = append(s.deleted, ref)
	return nil
}
func generatedDefinition() core.GeneratedValueDefinition {
	return core.GeneratedValueDefinition{Key: "proof", Purpose: "canary", Generator: core.RandomTokenGenerator{Type: "random_token", Bytes: 24, Format: "flag{%s}"}, ExposeAs: "PROOF"}
}
func TestGeneratedValueEnsureReusesAndDoesNotPersistPlaintext(t *testing.T) {
	repo := &valueRepoFake{items: map[string]core.GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	first, plain, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	second, again, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, plain, again)
	require.NotContains(t, fmt.Sprintf("%+v", first), string(plain))
	require.Len(t, repo.items, 1)
}
func TestGeneratedValueEnsureConcurrentReturnsOneInstance(t *testing.T) {
	repo := &valueRepoFake{items: map[string]core.GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
			require.NoError(t, err)
			ids <- v.ID
		}()
	}
	wg.Wait()
	close(ids)
	var id string
	for got := range ids {
		if id == "" {
			id = got
		}
		require.Equal(t, id, got)
	}
	require.Len(t, repo.items, 1)
	require.NotEmpty(t, secrets.deleted)
}
func TestGeneratedValueCompensatesSecretOnRepositoryFailure(t *testing.T) {
	repo := &valueRepoFake{items: map[string]core.GeneratedValueInstance{}, fail: true}
	secrets := &secretFake{values: map[string][]byte{}}
	_, _, err := NewGeneratedValueService(repo, secrets).Ensure(context.Background(), "box", 1, generatedDefinition())
	require.Error(t, err)
	require.Len(t, secrets.deleted, 1)
}
func TestGeneratedValueRetireDeletesSecret(t *testing.T) {
	repo := &valueRepoFake{items: map[string]core.GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	value, _, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	require.NoError(t, svc.Retire(context.Background(), value.ID))
	require.Contains(t, secrets.deleted, value.SecretRef)
}
