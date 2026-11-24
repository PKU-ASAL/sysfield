// Package serviceidentity manages deployment-owned identities with explicit scopes.
package serviceidentity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"os"
	"path/filepath"
	"strings"
)

// Ensure publishes a complete credential atomically. Never replaces an existing
// credential, including corrupt or unreadable files. Rotation is an operator action.
func Ensure(path string) error {
	if path == "" {
		return errors.New("service identity path required")
	}
	if _, err := os.Stat(path); err == nil {
		_, err = Read(path)
		return err
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".identity-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString("cf_internal_" + base64.RawURLEncoding.EncodeToString(b[:]) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		_, err = Read(path)
		return err
	}
	return err
}
func Read(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if !strings.HasPrefix(v, "cf_internal_") {
		return "", errors.New("service identity is corrupt")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(v, "cf_internal_"))
	if err != nil || len(decoded) != 32 {
		return "", errors.New("service identity is corrupt")
	}
	return v, nil
}

type Verifier struct{ Files map[string]string }

func (v Verifier) Authenticate(_ context.Context, raw string) (identity.Principal, error) {
	for subject, path := range v.Files {
		if path == "" {
			continue
		}
		token, err := Read(path)
		if err != nil {
			return identity.Principal{}, errors.New("internal service identity unavailable")
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(raw)) == 1 {
			scopes := []string{"scenario:read", "sla:targets:read"}
			if subject == "observations" {
				scopes = []string{"observations:write"}
			}
			return identity.Principal{Kind: identity.Service, SubjectID: subject, TokenID: "internal:" + subject, Scopes: scopes}, nil
		}
	}
	return identity.Principal{}, identity.ErrUnauthenticated
}
