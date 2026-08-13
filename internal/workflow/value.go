package workflow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core"
	"time"
)

type GeneratedValueService struct {
	repo    core.GeneratedValueRepository
	secrets core.SecretStore
}

func NewGeneratedValueService(repo core.GeneratedValueRepository, secrets core.SecretStore) *GeneratedValueService {
	return &GeneratedValueService{repo: repo, secrets: secrets}
}
func (s *GeneratedValueService) Ensure(ctx context.Context, sandboxID string, generation int64, definition core.GeneratedValueDefinition) (core.GeneratedValueInstance, []byte, error) {
	if sandboxID == "" || generation < 1 {
		return core.GeneratedValueInstance{}, nil, fmt.Errorf("invalid generated value identity")
	}
	random := make([]byte, definition.Generator.Bytes)
	if _, err := rand.Read(random); err != nil {
		return core.GeneratedValueInstance{}, nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(random)
	plain := []byte(token)
	if definition.Generator.Format != "" {
		plain = []byte(fmt.Sprintf(definition.Generator.Format, token))
	}
	digestBytes := sha256.Sum256(plain)
	aad := fmt.Sprintf("%s/%d/%s", sandboxID, generation, definition.Key)
	candidateRef, err := s.secrets.Put(ctx, aad, plain)
	if err != nil {
		return core.GeneratedValueInstance{}, nil, err
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		_ = s.secrets.Delete(context.Background(), candidateRef)
		return core.GeneratedValueInstance{}, nil, err
	}
	candidate := core.GeneratedValueInstance{ID: hex.EncodeToString(idBytes), SandboxID: sandboxID, Generation: generation, DefinitionKey: definition.Key, Purpose: definition.Purpose, SecretRef: candidateRef, Digest: hex.EncodeToString(digestBytes[:]), State: core.GeneratedValueActive, CreatedAt: time.Now().UTC()}
	winner, created, err := s.repo.EnsureGeneratedValue(ctx, candidate)
	if err != nil {
		_ = s.secrets.Delete(context.Background(), candidateRef)
		return core.GeneratedValueInstance{}, nil, err
	}
	if !created {
		_ = s.secrets.Delete(context.Background(), candidateRef)
		plain, err = s.secrets.Get(ctx, aad, winner.SecretRef)
		if err != nil {
			return core.GeneratedValueInstance{}, nil, err
		}
	}
	return winner, plain, nil
}
func (s *GeneratedValueService) Retire(ctx context.Context, id string) error {
	value, err := s.repo.RetireGeneratedValue(ctx, id)
	if err != nil {
		return err
	}
	return s.secrets.Delete(ctx, value.SecretRef)
}
