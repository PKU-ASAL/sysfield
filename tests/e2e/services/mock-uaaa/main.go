package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type authorization struct {
	nonce, challenge, redirectURI string
}

type server struct {
	issuer, clientID, clientSecret string
	key                            *rsa.PrivateKey
	signer                         jose.Signer
	mu                             sync.Mutex
	codes                          map[string]authorization
}

func main() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "e2e-key"))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{
		issuer:       getenv("MOCK_UAAA_ISSUER", "http://127.0.0.1:18080"),
		clientID:     getenv("MOCK_UAAA_CLIENT_ID", "cyberfield-e2e"),
		clientSecret: getenv("MOCK_UAAA_CLIENT_SECRET", "cyberfield-e2e-secret"),
		key:          key,
		signer:       signer,
		codes:        map[string]authorization{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("GET /oauth/userinfo", s.userinfo)
	mux.HandleFunc("GET /api/public/jwks", s.jwks)
	log.Printf("mock UAAA listening on :8080, issuer=%s", s.issuer)
	log.Fatal(http.ListenAndServe(":8080", mux))
}

func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != s.clientID || q.Get("response_type") != "code" || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "invalid authorization request", http.StatusBadRequest)
		return
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Hostname() != "127.0.0.1" || redirect.Scheme != "http" {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	code := randomToken()
	s.mu.Lock()
	s.codes[code] = authorization{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: redirect.String()}
	s.mu.Unlock()
	params := redirect.Query()
	params.Set("code", code)
	params.Set("state", q.Get("state"))
	redirect.RawQuery = params.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != s.clientID || r.Form.Get("client_secret") != s.clientSecret || r.Form.Get("grant_type") != "authorization_code" {
		http.Error(w, "invalid token request", http.StatusBadRequest)
		return
	}
	code := r.Form.Get("code")
	s.mu.Lock()
	auth, ok := s.codes[code]
	delete(s.codes, code)
	s.mu.Unlock()
	if !ok || auth.redirectURI != r.Form.Get("redirect_uri") || !validPKCE(r.Form.Get("code_verifier"), auth.challenge) {
		http.Error(w, "invalid authorization code", http.StatusBadRequest)
		return
	}
	now := time.Now()
	raw, err := jwt.Signed(s.signer).Claims(map[string]any{
		"iss": s.issuer, "aud": s.clientID, "sub": "e2e-admin-subject",
		"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "nonce": auth.nonce,
	}).Serialize()
	if err != nil {
		http.Error(w, "sign token", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"access_token": "e2e-access-token", "token_type": "Bearer", "expires_in": 600, "id_token": raw})
}

func (s *server) userinfo(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer e2e-access-token")) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]string{"sub": "e2e-admin-subject", "student_id": "e2e-admin", "name": "E2E Admin", "email": "e2e@example.test"})
}

func (s *server) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "e2e-key", Algorithm: "RS256", Use: "sig"}}})
}

func validPKCE(verifier, challenge string) bool {
	digest := sha256.Sum256([]byte(verifier))
	actual := base64.RawURLEncoding.EncodeToString(digest[:])
	return subtle.ConstantTimeCompare([]byte(actual), []byte(challenge)) == 1
}

func randomToken() string {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
