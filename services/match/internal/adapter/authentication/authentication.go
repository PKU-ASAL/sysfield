// Package authentication is the shared HTTP credential adapter for the API and gateway.
package authentication

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"strings"
)

const UserCookie = "sysfield_session"
const TeamCookie = "sysfield_team_session"

var ErrCSRF = errors.New("invalid request origin or CSRF token")

type Sessions interface {
	AuthenticateSession(context.Context, string, string) (identity.Principal, error)
}
type Tokens interface {
	Authenticate(context.Context, string) (identity.Principal, error)
}
type Authenticator struct {
	Internal Tokens
	Sessions Sessions
	Tokens   Tokens
	Origin   string
	Key      []byte
}
type principalKey struct{}

func WithPrincipal(ctx context.Context, p identity.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
func Principal(ctx context.Context) identity.Principal {
	p, _ := ctx.Value(principalKey{}).(identity.Principal)
	return p
}
func CSRF(key []byte, hash string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("csrf:" + hash))
	return hex.EncodeToString(mac.Sum(nil))
}
func (a *Authenticator) Authenticate(r *http.Request) (identity.Principal, error) {
	if values, ok := r.Header["Authorization"]; ok {
		if len(values) != 1 {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		f := strings.Fields(values[0])
		if len(f) != 2 || !strings.EqualFold(f[0], "Bearer") {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		if strings.HasPrefix(f[1], "cf_internal_") {
			if a.Internal == nil {
				return identity.Principal{}, identity.ErrUnauthenticated
			}
			return a.Internal.Authenticate(r.Context(), f[1])
		}
		if a.Tokens == nil {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		return a.Tokens.Authenticate(r.Context(), f[1])
	}
	user, ue := r.Cookie(UserCookie)
	team, te := r.Cookie(TeamCookie)
	if ue == nil && te == nil {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	var kind, raw string
	if ue == nil {
		kind = "user"
		raw = user.Value
	} else if te == nil {
		kind = "team"
		raw = team.Value
	} else {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	if raw == "" || a.Sessions == nil {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	hash := credentials.Hash(raw)
	p, err := a.Sessions.AuthenticateSession(r.Context(), kind, hash)
	if err != nil {
		return identity.Principal{}, err
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if a.Origin == "" || r.Header.Get("Origin") != a.Origin || !hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(CSRF(a.Key, hash))) {
			return identity.Principal{}, ErrCSRF
		}
	}
	return p, nil
}
