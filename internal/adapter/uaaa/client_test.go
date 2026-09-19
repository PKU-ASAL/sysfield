package uaaa

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestAuthorizationUsesPKCEStateAndNonce(t *testing.T) {
	c, err := New(context.Background(), Config{ClientID: "client", ClientSecret: "secret", Issuer: "https://issuer.example", AuthorizeURL: "https://issuer.example/authorize", TokenURL: "https://issuer.example/token", UserInfoURL: "https://issuer.example/userinfo", JWKSURL: "https://issuer.example/jwks", RedirectURL: "http://localhost:39888/auth/oauth/callback", Scope: "openid profile email", StudentIDKey: "student_id", NameKey: "name", EmailKey: "email"})
	require.NoError(t, err)
	u, err := url.Parse(c.AuthorizationURL("state", "nonce", "verifier"))
	require.NoError(t, err)
	require.Equal(t, "S256", u.Query().Get("code_challenge_method"))
	require.NotEmpty(t, u.Query().Get("code_challenge"))
	require.Equal(t, "state", u.Query().Get("state"))
	require.Equal(t, "nonce", u.Query().Get("nonce"))
	require.Empty(t, u.Query().Get("client_secret"))
}

func TestRemoteHTTPRequiresExplicitDevelopmentOptIn(t *testing.T) {
	cfg := Config{ClientID: "client", ClientSecret: "secret", Issuer: "http://mock-uaaa:8080", AuthorizeURL: "http://mock-uaaa:8080/authorize", TokenURL: "http://mock-uaaa:8080/token", UserInfoURL: "http://mock-uaaa:8080/userinfo", JWKSURL: "http://mock-uaaa:8080/jwks", RedirectURL: "http://localhost:39888/auth/oauth/callback", Scope: "openid", StudentIDKey: "student_id"}
	_, err := New(context.Background(), cfg)
	require.Error(t, err)
	cfg.AllowInsecureHTTP = true
	_, err = New(context.Background(), cfg)
	require.NoError(t, err)
}

func TestProfileRequiresExplicitStudentID(t *testing.T) {
	cfg := Config{StudentIDKey: "student_id", NameKey: "name", EmailKey: "email"}
	_, err := extractProfile(cfg, []byte(`{"sub":"2006194065","name":"Test"}`))
	require.Error(t, err)
	p, err := extractProfile(cfg, []byte(`{"sub":"subject-1","student_id":"2006194065","name":"Test","role":"super_admin"}`))
	require.NoError(t, err)
	require.Equal(t, "2006194065", p.StudentID)
	require.Equal(t, "subject-1", p.Subject)
}

func TestExchangeVerifiesSignedIDTokenAndUserInfo(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	require.NoError(t, err)
	var issuer string
	mode := "valid"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/jwks":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test-key", Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			require.NoError(t, r.ParseForm())
			require.Equal(t, "verifier", r.Form.Get("code_verifier"))
			require.Equal(t, "secret", r.Form.Get("client_secret"))
			claims := map[string]any{"iss": issuer, "aud": "client", "sub": "subject-1", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": "nonce"}
			switch mode {
			case "issuer":
				claims["iss"] = "https://wrong.example"
			case "audience":
				claims["aud"] = "other"
			case "expired":
				claims["exp"] = time.Now().Add(-time.Hour).Unix()
			case "nonce":
				claims["nonce"] = "other"
			}
			raw, err := jwt.Signed(signer).Claims(claims).Serialize()
			require.NoError(t, err)
			if mode == "signature" {
				raw = raw[:len(raw)-8] + "aaaaaaaa"
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "fixture-access", "token_type": "Bearer", "id_token": raw})
		case "/userinfo":
			require.Equal(t, "Bearer fixture-access", r.Header.Get("Authorization"))
			sub := "subject-1"
			if mode == "subject" {
				sub = "someone-else"
			}
			student := "2006194065"
			if mode == "student" {
				student = ""
			}
			json.NewEncoder(w).Encode(map[string]string{"sub": sub, "student_id": student, "name": "Test"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	issuer = server.URL
	c, err := New(context.Background(), Config{ClientID: "client", ClientSecret: "secret", Issuer: issuer, AuthorizeURL: issuer + "/authorize", TokenURL: issuer + "/token", UserInfoURL: issuer + "/userinfo", JWKSURL: issuer + "/jwks", RedirectURL: "http://localhost:39888/auth/oauth/callback", Scope: "openid", StudentIDKey: "student_id", NameKey: "name", EmailKey: "email"})
	require.NoError(t, err)
	for _, m := range []string{"valid", "issuer", "audience", "expired", "nonce", "subject", "student", "signature"} {
		t.Run(m, func(t *testing.T) {
			mode = m
			p, err := c.Exchange(context.Background(), "code", "verifier", "nonce")
			if m == "valid" {
				require.NoError(t, err)
				require.Equal(t, "2006194065", p.StudentID)
			} else {
				require.Error(t, err)
			}
		})
	}
}
