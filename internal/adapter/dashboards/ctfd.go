// Package dashboards adapts the two external data sources behind the
// management console's read-only dashboards: CTFd (the scoreboard) and
// Prometheus (the blackbox probe_success metrics behind the SLA view). Each
// client is a thin HTTP GET that reshapes the upstream JSON into the neutral
// types below, so the httpapi layer never parses CTFd or Prometheus payloads
// itself.
package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Standing is one CTFd scoreboard row: a team and its dynamic score. AccountID
// is CTFd's internal team id — the key for the per-team solves feed behind the
// score trend.
type Standing struct {
	Pos       int
	AccountID int
	Name      string
	Score     int
	Members   []Member
}

// Member is one account inside a team's scoreboard entry (CTFd reports the
// team and its members separately).
type Member struct {
	Name  string
	Score int
}

// CTFd is a minimal client for CTFd's public scoreboard API. The scoreboard
// endpoint is unauthenticated — it is the same data the public scoreboard page
// renders — so this client carries no token.
type CTFd struct {
	baseURL string
	client  *http.Client
}

// NewCTFd builds a CTFd client against a base URL like "http://ctfd:8000".
func NewCTFd(baseURL string) *CTFd {
	return &CTFd{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

// scoreboardResponse is the CTFd /api/v1/scoreboard wire shape. It mirrors only
// the fields the dashboard needs; CTFd sends far more.
type scoreboardResponse struct {
	Success bool          `json:"success"`
	Data    []rawStanding `json:"data"`
}

type rawStanding struct {
	Pos       int         `json:"pos"`
	AccountID int         `json:"account_id"`
	Name      string      `json:"name"`
	Score     int         `json:"score"`
	Members   []rawMember `json:"members"`
}

type rawMember struct {
	Name  string `json:"name"`
	Score int    `json:"score"`
}

// Standings returns the CTFd leaderboard, ordered as CTFd reports it (by rank).
func (c *CTFd) Standings(ctx context.Context) ([]Standing, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/scoreboard", nil)
	if err != nil {
		return nil, fmt.Errorf("dashboards: build scoreboard request: %w", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dashboards: get scoreboard: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dashboards: get scoreboard: status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("dashboards: read scoreboard: %w", err)
	}
	var payload scoreboardResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("dashboards: decode scoreboard: %w", err)
	}
	if !payload.Success {
		return nil, fmt.Errorf("dashboards: scoreboard returned success=false")
	}

	standings := make([]Standing, 0, len(payload.Data))
	for _, raw := range payload.Data {
		members := make([]Member, 0, len(raw.Members))
		for _, m := range raw.Members {
			members = append(members, Member{Name: m.Name, Score: m.Score})
		}
		standings = append(standings, Standing{
			Pos:       raw.Pos,
			AccountID: raw.AccountID,
			Name:      raw.Name,
			Score:     raw.Score,
			Members:   members,
		})
	}
	return standings, nil
}

// Solve is one accepted solve for a team: when it happened and the challenge's
// value. Note CTFd reports the challenge's current dynamic-scoring value, not
// the value at solve time — the score trend accepts that approximation.
type Solve struct {
	Date  time.Time
	Value int
}

// solvesResponse is the CTFd /api/v1/teams/{id}/solves wire shape. Like the
// scoreboard, this endpoint is public.
type solvesResponse struct {
	Success bool       `json:"success"`
	Data    []rawSolve `json:"data"`
}

type rawSolve struct {
	Date      time.Time `json:"date"`
	Challenge struct {
		Value int `json:"value"`
	} `json:"challenge"`
}

// TeamSolves returns one team's accepted solves in CTFd's order (oldest first).
func (c *CTFd) TeamSolves(ctx context.Context, accountID int) ([]Solve, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/v1/teams/%d/solves", c.baseURL, accountID), nil)
	if err != nil {
		return nil, fmt.Errorf("dashboards: build solves request: %w", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dashboards: get solves for team %d: %w", accountID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dashboards: get solves for team %d: status %d", accountID, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("dashboards: read solves for team %d: %w", accountID, err)
	}
	var payload solvesResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("dashboards: decode solves for team %d: %w", accountID, err)
	}
	if !payload.Success {
		return nil, fmt.Errorf("dashboards: solves for team %d returned success=false", accountID)
	}

	solves := make([]Solve, 0, len(payload.Data))
	for _, raw := range payload.Data {
		solves = append(solves, Solve{Date: raw.Date, Value: raw.Challenge.Value})
	}
	return solves, nil
}
