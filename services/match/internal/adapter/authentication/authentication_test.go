package authentication

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"net/http/httptest"
	"testing"
)

type sessions struct {
	err   error
	calls int
}

func (s *sessions) AuthenticateSession(context.Context, string, string) (identity.Principal, error) {
	s.calls++
	return identity.Principal{Kind: identity.User, SubjectID: "u"}, s.err
}
func TestCredentialSelection(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		two          bool
	}{{"invalid bearer", "Bearer wrong", false}, {"empty explicit authorization", "", false}, {"ambiguous cookies", "", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &sessions{}
			a := Authenticator{Sessions: s}
			r := httptest.NewRequest("GET", "/", nil)
			r.AddCookie(&http.Cookie{Name: UserCookie, Value: "cookie"})
			if tc.two {
				r.AddCookie(&http.Cookie{Name: TeamCookie, Value: "team"})
			} else {
				r.Header["Authorization"] = []string{tc.header}
			}
			if _, err := a.Authenticate(r); !errors.Is(err, identity.ErrUnauthenticated) {
				t.Fatalf("got %v", err)
			}
			if s.calls != 0 {
				t.Fatal("fell back to session")
			}
		})
	}
}
func TestSessionWritesAndUnavailableStorage(t *testing.T) {
	s := &sessions{}
	a := Authenticator{Sessions: s, Origin: "https://example.test", Key: []byte("key")}
	r := httptest.NewRequest("POST", "/", nil)
	r.AddCookie(&http.Cookie{Name: UserCookie, Value: "cookie"})
	if _, err := a.Authenticate(r); !errors.Is(err, ErrCSRF) {
		t.Fatal(err)
	}
	r.Header.Set("Origin", a.Origin)
	r.Header.Set("X-CSRF-Token", CSRF(a.Key, "wrong"))
	if _, err := a.Authenticate(r); !errors.Is(err, ErrCSRF) {
		t.Fatal(err)
	}
	s.err = errors.New("database unavailable")
	if _, err := a.Authenticate(r); !errors.Is(err, s.err) {
		t.Fatal(err)
	}
}

type internalTokens struct{}

func (internalTokens) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{Kind: identity.Service, SubjectID: "samplers", TokenID: "internal:samplers", Scopes: []string{"scenario:read"}}, nil
}
func TestInternalIdentityDoesNotNeedUserTokens(t *testing.T) {
	a := Authenticator{Internal: internalTokens{}}
	r := httptest.NewRequest("GET", "/v1/scenarios", nil)
	r.Header.Set("Authorization", "Bearer cf_internal_secret")
	p, err := a.Authenticate(r)
	if err != nil || p.SubjectID != "samplers" {
		t.Fatalf("%v %v", p, err)
	}
	r.Header.Set("Authorization", "Bearer cf_user")
	if _, err = a.Authenticate(r); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("user token reached internal verifier")
	}
}
