// Package ctfd adapts the CTFd admin API and the access plugin for the
// contestant-package assembly. It is a thin HTTP client — the httpapi layer
// never parses CTFd payloads itself.
//
// It exists separately from internal/adapter/dashboards because that client is
// read-only (public scoreboard/solves); this one carries the admin token and
// talks to admin endpoints plus the contestant-facing access plugin.
package ctfd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ChallengeRef is one flag→challenge mapping returned by the access plugin.
type ChallengeRef struct {
	FlagName    string `json:"flag_name"`
	ChallengeID int    `json:"challenge_id"`
}

// Bundle is the contestant access bundle the CTFd access plugin returns: the
// WireGuard config, the captain's CTFd API token, the task text, and the
// flag→challenge mapping. It is exactly what the submit-flag skill needs.
type Bundle struct {
	AssignmentID    string
	WireGuardConfig string
	TeamToken       string
	Task            string
	Challenges      []ChallengeRef
}

// Client talks to CTFd's admin API (with the preset admin token) and to the
// access plugin (with reconstructed captain credentials).
type Client struct {
	syncMu     sync.Mutex
	baseURL    string
	adminToken string
	client     *http.Client
}

// NewClient builds a CTFd client against a base URL like "http://ctfd:8000".
func NewClient(baseURL, adminToken string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		adminToken: adminToken,
		client:     &http.Client{Timeout: 15 * time.Second},
	}
}

type connectionInfo struct {
	FlagName           string `json:"flag_name,omitempty"`
	CampaignID         string `json:"campaign_id"`
	ScenarioRevisionID string `json:"scenario_revision_id"`
}

type challengeListResponse struct {
	Success bool `json:"success"`
	Data    []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"data"`
}

type challengeResponse struct {
	Success bool `json:"success"`
	Data    struct {
		ID             int    `json:"id"`
		ConnectionInfo string `json:"connection_info"`
	} `json:"data"`
}

// ChallengeID returns the CTFd challenge id belonging to one (campaign,
// scenario revision) pair. A scenario revision may be reused across campaigns,
// and each campaign has its own challenge, so both ids disambiguate. The admin
// list endpoint omits connection_info, so it lists ids then fetches each
// challenge singly — an N+1 walk, but a CTF has few challenges.
func (c *Client) ChallengeID(ctx context.Context, campaignID, revisionID string) (int, error) {
	var list challengeListResponse
	if err := c.adminGet(ctx, "/api/v1/challenges", &list); err != nil {
		return 0, err
	}
	if !list.Success {
		return 0, fmt.Errorf("ctfd: list challenges returned success=false")
	}

	for _, ch := range list.Data {
		var single challengeResponse
		if err := c.adminGet(ctx, "/api/v1/challenges/"+strconv.Itoa(ch.ID), &single); err != nil {
			return 0, err
		}
		if single.Data.ConnectionInfo == "" {
			continue
		}
		var info connectionInfo
		if err := json.Unmarshal([]byte(single.Data.ConnectionInfo), &info); err != nil {
			continue
		}
		if info.CampaignID == campaignID && info.ScenarioRevisionID == revisionID {
			return single.Data.ID, nil
		}
	}
	return 0, fmt.Errorf("ctfd: no challenge for campaign %s scenario revision %s", campaignID, revisionID)
}

type accessRequest struct {
	ChallengeID int    `json:"challenge_id"`
	Username    string `json:"username"`
	Password    string `json:"password"`
}

type accessResponse struct {
	AssignmentID    string         `json:"assignment_id"`
	WireGuardConfig string         `json:"wireguard_config"`
	TeamToken       string         `json:"team_token"`
	Task            string         `json:"task"`
	Challenges      []ChallengeRef `json:"challenges"`
}

// Access calls the CTFd access plugin, which validates the captain credentials,
// mints a WireGuard credential (via cyberfieldd's grantAccess) and a captain
// API token, and returns the full bundle.
func (c *Client) Access(ctx context.Context, challengeID int, username, password string) (Bundle, error) {
	body, err := json.Marshal(accessRequest{ChallengeID: challengeID, Username: username, Password: password})
	if err != nil {
		return Bundle{}, fmt.Errorf("ctfd: marshal access request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/cyberfield/access", bytes.NewReader(body))
	if err != nil {
		return Bundle{}, fmt.Errorf("ctfd: build access request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return Bundle{}, fmt.Errorf("ctfd: access: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Bundle{}, fmt.Errorf("ctfd: read access: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// The access plugin returns {"error": "..."} on failure; surface it.
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return Bundle{}, fmt.Errorf("ctfd: access: %s", e.Error)
		}
		return Bundle{}, fmt.Errorf("ctfd: access: status %d", resp.StatusCode)
	}

	var out accessResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Bundle{}, fmt.Errorf("ctfd: decode access: %w", err)
	}
	return Bundle{
		AssignmentID:    out.AssignmentID,
		WireGuardConfig: out.WireGuardConfig,
		TeamToken:       out.TeamToken,
		Task:            out.Task,
		Challenges:      out.Challenges,
	}, nil
}

type attemptRequest struct {
	ChallengeID int    `json:"challenge_id"`
	Submission  string `json:"submission"`
}

type attemptResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Status string `json:"status"`
	} `json:"data"`
}

// Attempt submits a flag to CTFd's scoring endpoint on behalf of the captain
// whose token is passed in, returning CTFd's verdict ("correct"/"incorrect").
func (c *Client) Attempt(ctx context.Context, teamToken string, challengeID int, submission string) (string, error) {
	body, err := json.Marshal(attemptRequest{ChallengeID: challengeID, Submission: submission})
	if err != nil {
		return "", fmt.Errorf("ctfd: marshal attempt request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/challenges/attempt", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("ctfd: build attempt request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Token "+teamToken)

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ctfd: attempt: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("ctfd: read attempt: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ctfd: attempt: status %d", resp.StatusCode)
	}

	var out attemptResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("ctfd: decode attempt: %w", err)
	}
	return out.Data.Status, nil
}

// adminGet issues an authenticated GET against the CTFd admin API and decodes
// the JSON body into out.
func (c *Client) adminGet(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("ctfd: build request: %w", err)
	}
	req.Header.Set("Authorization", "Token "+c.adminToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("ctfd: %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ctfd: %s: status %d", path, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("ctfd: read %s: %w", path, err)
	}
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("ctfd: decode %s: %w", path, err)
	}
	return nil
}

// adminPost issues an authenticated POST against the CTFd admin API and decodes
// the JSON body into out (nil when the caller only needs success).
func (c *Client) adminPost(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("ctfd: marshal %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("ctfd: build %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Token "+c.adminToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("ctfd: %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("ctfd: %s: status %d", path, resp.StatusCode)
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("ctfd: read %s: %w", path, err)
	}
	if out != nil && len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, out); err != nil {
			return fmt.Errorf("ctfd: decode %s: %w", path, err)
		}
	}
	return nil
}

type ctfdAccount struct {
	ID    int    `json:"id"`
	Email string `json:"email"`
}

type ctfdAccountList struct {
	Data []ctfdAccount `json:"data"`
}

type ctfdCreatedID struct {
	Data struct {
		ID int `json:"id"`
	} `json:"data"`
}

// EnsureCaptain creates (or reuses) the CTFd captain user, team, and membership
// for a dynamically-added CyberField team, mirroring scripts/ctfd.py's
// ensure_team so the access plugin can validate the captain on package assembly:
// captain name = {campaign}-{team}, password = team id. It is idempotent —
// repeated calls reuse the existing user/team by email.
func (c *Client) EnsureCaptain(ctx context.Context, campaignID, teamID, teamName string) error {
	if teamName == "" {
		teamName = teamID
	}
	captainName := campaignID + "-" + teamID
	captainEmail := captainName + "@cyberfield.local"

	uid, err := c.ensureUser(ctx, captainName, captainEmail, teamID)
	if err != nil {
		return err
	}
	tid, err := c.ensureTeam(ctx, "["+campaignID+"] "+teamName, captainEmail, teamID)
	if err != nil {
		return err
	}
	// Check membership first. CTFd returns 400 for duplicate membership, while
	// this operation is intentionally idempotent for package retries.
	var members struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := c.adminGet(ctx, fmt.Sprintf("/api/v1/teams/%d/members", tid), &members); err != nil {
		return err
	}
	for _, raw := range members.Data {
		// CTFd 3.x returns member IDs; some installations return expanded users.
		var id int
		if json.Unmarshal(raw, &id) == nil && id == uid {
			return nil
		}
		var member struct {
			ID     int `json:"id"`
			UserID int `json:"user_id"`
		}
		if json.Unmarshal(raw, &member) == nil && (member.ID == uid || member.UserID == uid) {
			return nil
		}
	}
	if err := c.adminPost(ctx, fmt.Sprintf("/api/v1/teams/%d/members", tid), map[string]any{"user_id": uid}, nil); err != nil {
		return fmt.Errorf("ctfd: team %d add member %d: %w", tid, uid, err)
	}
	return nil
}

// ensureUser looks up the captain user by email and creates it when absent.
func (c *Client) ensureUser(ctx context.Context, name, email, password string) (int, error) {
	var list ctfdAccountList
	if err := c.adminGet(ctx, "/api/v1/users?field=email&q="+url.QueryEscape(email), &list); err != nil {
		return 0, err
	}
	if len(list.Data) > 0 {
		return list.Data[0].ID, nil
	}
	var created ctfdCreatedID
	if err := c.adminPost(ctx, "/api/v1/users", map[string]any{
		"name": name, "email": email, "password": password, "type": "user", "verified": true,
	}, &created); err != nil {
		return 0, err
	}
	return created.Data.ID, nil
}

// ensureTeam looks up the CTFd team by email and creates it when absent.
func (c *Client) ensureTeam(ctx context.Context, name, email, password string) (int, error) {
	var list ctfdAccountList
	if err := c.adminGet(ctx, "/api/v1/teams?field=email&q="+url.QueryEscape(email), &list); err != nil {
		return 0, err
	}
	if len(list.Data) > 0 {
		return list.Data[0].ID, nil
	}
	var created ctfdCreatedID
	if err := c.adminPost(ctx, "/api/v1/teams", map[string]any{
		"name": name, "email": email, "password": password,
	}, &created); err != nil {
		return 0, err
	}
	return created.Data.ID, nil
}
