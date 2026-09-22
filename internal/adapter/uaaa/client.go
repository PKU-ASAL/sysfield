// Package uaaa implements the server-side OIDC authorization code flow.
package uaaa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type Config struct {
	ClientID, ClientSecret, AuthorizeURL, TokenURL, UserInfoURL, Issuer, JWKSURL, RedirectURL string
	Scope, StudentIDKey, NameKey, EmailKey, SuperAdminStudentID                               string
	AllowInsecureHTTP                                                                         bool
}

type Profile struct {
	Subject, StudentID, Name, Email string
	Raw                             json.RawMessage
}
type Client struct {
	config   Config
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	http     *http.Client
}

func New(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, errors.New("OAuth client credentials are required")
	}
	for _, raw := range []string{cfg.AuthorizeURL, cfg.TokenURL, cfg.UserInfoURL, cfg.Issuer, cfg.JWKSURL, cfg.RedirectURL} {
		u, err := url.Parse(raw)
		localHTTP := u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
		if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && !localHTTP && !cfg.AllowInsecureHTTP) {
			return nil, errors.New("OAuth URLs must use HTTPS (HTTP allowed only for localhost)")
		}
	}
	if cfg.StudentIDKey == "" {
		return nil, errors.New("OAuth student ID claim must be configured")
	}
	scopes := strings.Fields(cfg.Scope)
	hasOpenID := false
	for _, scope := range scopes {
		if scope == "openid" {
			hasOpenID = true
		}
	}
	if !hasOpenID {
		return nil, errors.New("OAuth scope must include openid")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	return &Client{config: cfg, http: client, oauth: oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.RedirectURL, Scopes: scopes, Endpoint: oauth2.Endpoint{AuthURL: cfg.AuthorizeURL, TokenURL: cfg.TokenURL, AuthStyle: oauth2.AuthStyleInParams}}, verifier: oidc.NewVerifier(cfg.Issuer, oidc.NewRemoteKeySet(ctx, cfg.JWKSURL), &oidc.Config{ClientID: cfg.ClientID, SupportedSigningAlgs: []string{"RS256"}})}, nil
}
func (c *Client) AuthorizationURL(state, nonce, verifier string) string {
	return c.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
}
func (c *Client) Exchange(ctx context.Context, code, verifier, nonce string) (Profile, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.http)
	token, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Profile{}, errors.New("UAAA token exchange failed")
	}
	rawID, ok := token.Extra("id_token").(string)
	if !ok || rawID == "" {
		return Profile{}, errors.New("UAAA did not return an ID token")
	}
	id, err := c.verifier.Verify(ctx, rawID)
	if err != nil {
		return Profile{}, errors.New("UAAA ID token verification failed")
	}
	if id.Nonce != nonce || nonce == "" {
		return Profile{}, errors.New("UAAA nonce mismatch")
	}
	if id.AccessTokenHash != "" {
		if err := id.VerifyAccessToken(token.AccessToken); err != nil {
			return Profile{}, errors.New("UAAA access token mismatch")
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.config.UserInfoURL, nil)
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	res, err := c.http.Do(req)
	if err != nil {
		return Profile{}, errors.New("UAAA userinfo request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("UAAA userinfo returned %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Profile{}, errors.New("UAAA userinfo read failed")
	}
	profile, err := extractProfile(c.config, raw)
	if err != nil {
		return Profile{}, err
	}
	if profile.Subject != id.Subject {
		return Profile{}, errors.New("UAAA userinfo subject mismatch")
	}
	return profile, nil
}

var studentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func extractProfile(cfg Config, raw []byte) (Profile, error) {
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return Profile{}, errors.New("invalid UAAA userinfo")
	}
	claim := func(key string) string {
		var v any = values
		for _, part := range strings.Split(key, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				return ""
			}
			v = m[part]
		}
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	p := Profile{Subject: claim("sub"), StudentID: claim(cfg.StudentIDKey), Name: claim(cfg.NameKey), Email: claim(cfg.EmailKey), Raw: raw}
	if p.Subject == "" || !studentPattern.MatchString(p.StudentID) {
		return Profile{}, errors.New("UAAA userinfo is missing a valid subject or configured student ID claim")
	}
	return p, nil
}
