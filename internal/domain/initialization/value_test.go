package initialization

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type valueRepoFake struct {
	mu    sync.Mutex
	items map[string]GeneratedValueInstance
	fail  bool
}

func (r *valueRepoFake) EnsureGeneratedValue(_ context.Context, v GeneratedValueInstance) (GeneratedValueInstance, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return GeneratedValueInstance{}, false, sandbox.ErrConflict
	}
	key := v.TupleKey()
	if got, ok := r.items[key]; ok {
		return got, false, nil
	}
	r.items[key] = v
	return v, true, nil
}
func (r *valueRepoFake) RetireGeneratedValue(_ context.Context, id string) (GeneratedValueInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, v := range r.items {
		if v.ID == id {
			v.State = GeneratedValueRetired
			r.items[key] = v
			return v, nil
		}
	}
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}
func (r *valueRepoFake) GetGeneratedValueByID(_ context.Context, id string) (GeneratedValueInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.items {
		if v.ID == id {
			return v, nil
		}
	}
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}

type secretFake struct {
	mu        sync.Mutex
	values    map[string][]byte
	deleted   []string
	next      int
	deleteErr error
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.values[ref]...), nil
}
func (s *secretFake) Delete(_ context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.values, ref)
	s.deleted = append(s.deleted, ref)
	return nil
}

func (s *secretFake) setDeleteError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteErr = err
}

func (s *secretFake) has(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.values[ref]
	return ok
}

func (s *secretFake) counts() (values, deleted int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.values), len(s.deleted)
}

func (r *valueRepoFake) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

func TestGeneratedValueRejectsInvalidDefinitionBeforeAllocation(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	bad := generatedDefinition()
	bad.Generator.Bytes = -1
	_, _, err := NewGeneratedValueService(repo, secrets).Ensure(context.Background(), "box", 1, bad)
	require.Error(t, err)
	require.Zero(t, secrets.next)
}
func TestGeneratedValueReportsCompensationDeleteFailure(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}, fail: true}
	secrets := &secretFake{values: map[string][]byte{}, deleteErr: errors.New("delete failed")}
	_, _, err := NewGeneratedValueService(repo, secrets).Ensure(context.Background(), "box", 1, generatedDefinition())
	require.ErrorContains(t, err, "delete failed")
	require.ErrorContains(t, err, "conflict")
}
func TestGeneratedValueRetireRetriesSecretDeletion(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	value, _, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	secrets.setDeleteError(errors.New("temporary"))
	require.Error(t, svc.Retire(context.Background(), value.ID))
	require.Equal(t, GeneratedValueActive, repo.items[value.TupleKey()].State, "failed external deletion must remain retryable")
	secrets.setDeleteError(nil)
	require.NoError(t, svc.Retire(context.Background(), value.ID))
	require.False(t, secrets.has(value.SecretRef))
}

func TestGeneratedValueRetireTreatsMissingSecretAsAlreadyDeleted(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	value, _, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	secrets.setDeleteError(sandbox.ErrNotFound)
	require.NoError(t, svc.Retire(context.Background(), value.ID))
	require.Equal(t, GeneratedValueRetired, repo.items[value.TupleKey()].State)
}
func TestGeneratedValueIDRandomFailureReportsCleanupFailure(t *testing.T) {
	original := readValueRandom
	t.Cleanup(func() { readValueRandom = original })
	calls := 0
	readValueRandom = func(p []byte) (int, error) {
		calls++
		if calls == 2 {
			return 0, errors.New("rng failed")
		}
		for i := range p {
			p[i] = 1
		}
		return len(p), nil
	}
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}, deleteErr: errors.New("cleanup failed")}
	_, _, err := NewGeneratedValueService(repo, secrets).Ensure(context.Background(), "box", 1, generatedDefinition())
	require.ErrorContains(t, err, "rng failed")
	require.ErrorContains(t, err, "cleanup failed")
}

type ambiguousRepo struct{}

func (ambiguousRepo) EnsureGeneratedValue(context.Context, GeneratedValueInstance) (GeneratedValueInstance, bool, error) {
	return GeneratedValueInstance{}, false, &GeneratedValuePersistenceError{Err: errors.New("commit unknown"), CandidateMayBeCommitted: true}
}
func (ambiguousRepo) RetireGeneratedValue(context.Context, string) (GeneratedValueInstance, error) {
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}
func (ambiguousRepo) GetGeneratedValueByID(context.Context, string) (GeneratedValueInstance, error) {
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}
func TestGeneratedValueDoesNotDeleteSecretWhenCommitIsAmbiguous(t *testing.T) {
	secrets := &secretFake{values: map[string][]byte{}}
	_, _, err := NewGeneratedValueService(ambiguousRepo{}, secrets).Ensure(context.Background(), "box", 1, generatedDefinition())
	require.ErrorContains(t, err, "commit unknown")
	values, deleted := secrets.counts()
	require.Zero(t, deleted)
	require.Equal(t, 1, values)
}
func generatedDefinition() GeneratedValueDefinition {
	return GeneratedValueDefinition{Key: "proof", Purpose: "canary", Generator: RandomTokenGenerator{Type: "random_token", Bytes: 24, Format: "flag{%s}"}, ExposeAs: "PROOF"}
}
func TestGeneratedValueEnsureReusesAndDoesNotPersistPlaintext(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	first, plain, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	second, again, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, plain, again)
	require.NotContains(t, fmt.Sprintf("%+v", first), string(plain))
	require.Equal(t, 1, repo.count())
}
func TestGeneratedValueEnsureConcurrentReturnsOneInstance(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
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
	require.Equal(t, 1, repo.count())
	_, deleted := secrets.counts()
	require.NotZero(t, deleted)
}
func TestGeneratedValueCompensatesSecretOnRepositoryFailure(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}, fail: true}
	secrets := &secretFake{values: map[string][]byte{}}
	_, _, err := NewGeneratedValueService(repo, secrets).Ensure(context.Background(), "box", 1, generatedDefinition())
	require.Error(t, err)
	_, deleted := secrets.counts()
	require.Equal(t, 1, deleted)
}
func TestGeneratedValueRetireDeletesSecret(t *testing.T) {
	repo := &valueRepoFake{items: map[string]GeneratedValueInstance{}}
	secrets := &secretFake{values: map[string][]byte{}}
	svc := NewGeneratedValueService(repo, secrets)
	value, _, err := svc.Ensure(context.Background(), "box", 1, generatedDefinition())
	require.NoError(t, err)
	require.NoError(t, svc.Retire(context.Background(), value.ID))
	require.False(t, secrets.has(value.SecretRef))
}
