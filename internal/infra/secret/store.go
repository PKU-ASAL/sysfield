package secret

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

type LocalStore struct {
	root string
	aead cipher.AEAD
}

var referencePattern = regexp.MustCompile(`^[a-f0-9]{32}\.secret$`)

const maxEnvelopeSize int64 = 2048

func DecodeMasterKey(raw string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("master key must be padded base64 encoding of 32 bytes")
	}
	return key, nil
}
func NewLocalStore(root string, key []byte) (*LocalStore, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("master key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &LocalStore{root: root, aead: aead}, nil
}
func (s *LocalStore) Put(ctx context.Context, aad string, plaintext []byte) (string, error) {
	if aad == "" {
		return "", fmt.Errorf("AAD is required")
	}
	if int64(1+s.aead.NonceSize()+len(plaintext)+s.aead.Overhead()) > maxEnvelopeSize {
		return "", fmt.Errorf("secret envelope size exceeds limit")
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return "", err
	}
	if err := os.Chmod(s.root, 0700); err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := s.aead.Seal(nil, nonce, plaintext, []byte(aad))
	id := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, id); err != nil {
		return "", err
	}
	ref := hex.EncodeToString(id) + ".secret"
	tmp, err := os.CreateTemp(s.root, ".secret-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return "", err
	}
	raw := append([]byte{1}, nonce...)
	raw = append(raw, ciphertext...)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, filepath.Join(s.root, ref)); err != nil {
		return "", err
	}
	if err := syncDirectory(s.root); err != nil {
		removeErr := os.Remove(filepath.Join(s.root, ref))
		syncErr := syncDirectory(s.root)
		return "", errors.Join(err, removeErr, syncErr)
	}
	return ref, nil
}
func (s *LocalStore) Get(ctx context.Context, aad, ref string) ([]byte, error) {
	if !referencePattern.MatchString(ref) || aad == "" {
		return nil, fmt.Errorf("invalid secret reference")
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	file, err := os.OpenFile(filepath.Join(s.root, ref), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxEnvelopeSize {
		return nil, fmt.Errorf("secret envelope size or type invalid")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxEnvelopeSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxEnvelopeSize {
		return nil, fmt.Errorf("secret envelope size invalid")
	}
	offset := 1 + s.aead.NonceSize()
	if len(raw) < offset || raw[0] != 1 {
		return nil, fmt.Errorf("invalid secret envelope")
	}
	plaintext, err := s.aead.Open(nil, raw[1:offset], raw[offset:], []byte(aad))
	if err != nil {
		return nil, fmt.Errorf("decrypt secret: %w", err)
	}
	return plaintext, nil
}
func (s *LocalStore) Delete(ctx context.Context, ref string) error {
	if !referencePattern.MatchString(ref) {
		return fmt.Errorf("invalid secret reference")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	err := os.Remove(filepath.Join(s.root, ref))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncDirectory(s.root)
}
func syncDirectory(name string) error {
	dir, err := os.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
