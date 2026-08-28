package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/stretchr/testify/require"
)

const campusRecordsTimeout = 90 * time.Minute

// pilotAccessLease mirrors the sandbox-level access-lease API response. It is
// intentionally DISTINCT from the assignment connection flow used by the
// competition pilot gate.
type pilotAccessLease struct {
	ID           string `json:"id"`
	SandboxID    string `json:"sandbox_id"`
	State        string `json:"state"`
	ExpiresAt    string `json:"expires_at"`
	ProfileToken string `json:"profile_token,omitempty"`
}

// pilotSandboxView carries only the fields the gate reads from GET /v1/sandboxes/{id}.
type pilotSandboxView struct {
	ID             string               `json:"id"`
	State          string               `json:"state"`
	Generation     int64                `json:"generation"`
	Initialization *pilotInitialization `json:"initialization,omitempty"`
}

type pilotInitialization struct {
	GeneratedValues []pilotGeneratedValue `json:"generated_values"`
}

type pilotGeneratedValue struct {
	DefinitionKey string `json:"definition_key"`
	Purpose       string `json:"purpose"`
	Digest        string `json:"digest"`
}

func TestCampaignL3EasyBlackBoxGate(t *testing.T) {
	if os.Getenv("CYBERFIELD_CAMPAIGN_L3_EASY_E2E") != "1" {
		t.Skip("set CYBERFIELD_CAMPAIGN_L3_EASY_E2E=1 for the real campaign-L3-easy black-box gate")
	}
	apiURL := strings.TrimRight(os.Getenv("CYBERFIELD_API_URL"), "/")
	adminToken := os.Getenv("CYBERFIELD_ADMIN_TOKEN")
	require.NotEmpty(t, apiURL)
	require.NotEmpty(t, adminToken)
	api := &pilotAPI{t: t, baseURL: apiURL, admin: adminToken, client: &http.Client{Timeout: 45 * time.Second}}

	ctx, cancel := context.WithTimeout(context.Background(), campusRecordsTimeout)
	defer cancel()
	runID := fmt.Sprintf("campus-%d", time.Now().UnixNano())
	competitionID := runID
	teamIDs := []string{runID + "-team-a", runID + "-team-b"}
	challengeIDs := []string{runID + "-challenge-a", runID + "-challenge-b"}

	revision := api.publishBundle(ctx, "campaign-L3-easy", filepath.Join("..", "..", "assets", "scenarios", "campaign-L3-easy"))

	// NOTE: competition.Service.BeginPreparation currently requires EXACTLY two
	// teams and two challenges (ExpectedItems = 2*2 = 4). The gate therefore
	// provisions the API-minimal competition and exercises ONE of the four
	// Sandboxes; both challenges reference the same campaign-L3-easy revision.
	var created competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions", map[string]any{"id": competitionID, "name": "CyberField campaign-L3-easy " + runID}, &created)
	require.Equal(t, competition.CompetitionDraft, created.State)

	for _, teamID := range teamIDs {
		var team pilotTeam
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/teams", map[string]any{"id": teamID, "name": teamID}, &team)
		require.NotEmpty(t, team.AccessToken)
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/teams", map[string]any{"id": teamID, "expected_version": 1}, nil)
	}
	for _, challengeID := range challengeIDs {
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/challenges", map[string]any{"id": challengeID, "name": challengeID, "revision_id": revision.ID, "preparation_lane": competition.PreparationLaneSerialized}, nil)
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/challenges", map[string]any{"id": challengeID, "expected_version": 1}, nil)
	}

	var frozen competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/freeze", map[string]any{"expected_version": 1}, &frozen)
	require.Equal(t, competition.CompetitionFrozen, frozen.State)

	preflight := api.waitPreflight(ctx, competitionID, frozen.Version)
	require.True(t, preflight.Passed(), "preflight checks: %+v", preflight.Checks)

	var preparation competition.Preparation
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/prepare", map[string]any{"expected_version": frozen.Version, "preflight_id": preflight.ID}, &preparation)
	require.Equal(t, 4, preparation.ExpectedItems)

	view := api.waitPreparation(ctx, competitionID, preparation.ID, func(v competition.PreparationView) bool {
		if len(v.Items) != 4 {
			return false
		}
		for _, item := range v.Items {
			if item.Stage != competition.StageReady || item.SandboxID == "" || item.SandboxGeneration < 1 {
				return false
			}
		}
		return true
	})
	require.Len(t, view.Items, 4)

	// Exercise the first ready Sandbox; every challenge references the same
	// campaign-L3-easy revision, so any Sandbox is equivalent for the gate.
	target := view.Items[0]
	sandboxID := target.SandboxID
	api.waitSandboxState(ctx, sandboxID, "ready")

	expectedDigest := canaryGeneratedValueDigest(api.getSandbox(ctx, sandboxID))

	// Sandbox-level access lease (NOT the assignment connection flow).
	lease := api.createAccessLease(ctx, sandboxID)
	api.waitAccessLease(ctx, lease.ID, "active")
	profile := api.downloadAccessProfile(ctx, lease.ID, lease.ProfileToken, http.StatusOK)
	require.Contains(t, profile, "[Interface]")
	require.Contains(t, profile, "AllowedIPs = ")
	api.downloadAccessProfile(ctx, lease.ID, lease.ProfileToken, http.StatusGone)

	targetCIDR := profileAllowedIPs(t, profile)
	require.NotEmpty(t, targetCIDR, "profile has no AllowedIPs CIDR")

	profilePath := filepath.Join(t.TempDir(), "cyberfield.conf")
	require.NoError(t, os.WriteFile(profilePath, []byte(profile), 0o600))

	canary := extractCanary(t, runCampaignL3EasyGate(t, ctx, profilePath, targetCIDR))

	require.NotEmpty(t, expectedDigest, "sandbox must expose a canary digest")
	sum := sha256.Sum256([]byte(canary))
	require.Equal(t, expectedDigest, hex.EncodeToString(sum[:]), "recovered canary digest must match the initialization generated-value digest")

	// Cleanup: revoke the lease, then drive the Competition to Ended, destroy
	// every Sandbox, and archive with metadata scrub (mirrors the pilot gate).
	api.revokeAccessLease(ctx, lease.ID)
	api.waitAccessLease(ctx, lease.ID, "revoked")

	var ready competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/ready", map[string]any{"expected_version": preparation.FrozenVersion + 1, "preparation_id": preparation.ID}, &ready)
	require.Equal(t, competition.CompetitionReady, ready.State)

	var running competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/open", map[string]any{"expected_version": ready.Version}, &running)
	require.Equal(t, competition.CompetitionRunning, running.State)

	var ended competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/end", map[string]any{"expected_version": running.Version}, &ended)
	require.Equal(t, competition.CompetitionEnded, ended.State)

	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/destroy", map[string]any{"expected_version": ended.Version}, nil)

	allSandboxIDs := make([]string, 0, len(view.Items))
	for _, item := range view.Items {
		allSandboxIDs = append(allSandboxIDs, item.SandboxID)
	}
	api.waitSandboxesDestroyed(ctx, allSandboxIDs)

	var archived competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/archive", map[string]any{"expected_version": ended.Version, "clean": true}, &archived)
	require.Equal(t, competition.CompetitionArchived, archived.State)

	// Zero-residual assertions.
	require.Equal(t, "destroyed", api.sandboxState(ctx, sandboxID))
	require.Equal(t, "revoked", api.accessLeaseState(ctx, lease.ID))
	api.assertSysboxTopologyGone(ctx, sandboxID, target.SandboxGeneration)
}

// canaryGeneratedValueDigest returns the initialization generated-value digest
// for the canary value. internal/initialization stores a plain SHA-256 hex
// digest of the formatted plaintext ("canary{...}"), so the recovered canary
// can be compared directly.
func canaryGeneratedValueDigest(box pilotSandboxView) string {
	if box.Initialization == nil {
		return ""
	}
	for _, value := range box.Initialization.GeneratedValues {
		if value.Purpose == "canary" {
			return value.Digest
		}
	}
	return ""
}

func profileAllowedIPs(t *testing.T, profile string) string {
	t.Helper()
	for _, line := range strings.Split(profile, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "AllowedIPs = ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "AllowedIPs = "))
		}
	}
	return ""
}

func runCampaignL3EasyGate(t *testing.T, ctx context.Context, profilePath, targetCIDR string) string {
	t.Helper()
	script := filepath.Join("..", "..", "scripts", "pilot", "campaign-L3-easy-e2e.sh")
	cmd := exec.CommandContext(ctx, "sh", script, profilePath, targetCIDR)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("campaign-L3-easy gate script failed: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func extractCanary(t *testing.T, output string) string {
	t.Helper()
	canary := regexp.MustCompile(`canary\{[^{}\s]+\}`).FindString(output)
	require.NotEmpty(t, canary, "gate script stdout contained no canary{...}: %q", output)
	require.Regexp(t, `^canary\{[^{}\s]+\}$`, canary)
	return canary
}

func (p *pilotAPI) getSandbox(ctx context.Context, sandboxID string) pilotSandboxView {
	p.t.Helper()
	var box pilotSandboxView
	p.jsonRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(sandboxID), p.admin, nil, "", http.StatusOK, &box)
	return box
}

func (p *pilotAPI) sandboxState(ctx context.Context, sandboxID string) string {
	p.t.Helper()
	var box struct {
		State string `json:"state"`
	}
	p.jsonRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(sandboxID), p.admin, nil, "", http.StatusOK, &box)
	return box.State
}

func (p *pilotAPI) createAccessLease(ctx context.Context, sandboxID string) pilotAccessLease {
	p.t.Helper()
	var lease pilotAccessLease
	p.adminJSON(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/access-leases", nil, &lease)
	require.NotEmpty(p.t, lease.ID)
	require.NotEmpty(p.t, lease.ProfileToken)
	return lease
}

func (p *pilotAPI) waitAccessLease(ctx context.Context, leaseID, state string) pilotAccessLease {
	p.t.Helper()
	var last pilotAccessLease
	for {
		p.jsonRequest(ctx, http.MethodGet, "/v1/access-leases/"+url.PathEscape(leaseID), p.admin, nil, "", http.StatusOK, &last)
		if last.State == state {
			return last
		}
		if last.State == "failed" {
			require.FailNow(p.t, "access lease failed", leaseID)
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "access lease %s last state: %s", leaseID, last.State)
		case <-time.After(time.Second):
		}
	}
}

func (p *pilotAPI) downloadAccessProfile(ctx context.Context, leaseID, token string, expected int) string {
	p.t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/access-leases/"+url.PathEscape(leaseID)+"/profile", nil)
	require.NoError(p.t, err)
	req.Header.Set("Authorization", "Bearer "+p.admin)
	req.Header.Set("X-CyberField-Profile-Token", token)
	resp, err := p.client.Do(req)
	require.NoError(p.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	require.NoError(p.t, err)
	require.Equal(p.t, expected, resp.StatusCode, "%s", raw)
	return string(raw)
}

func (p *pilotAPI) revokeAccessLease(ctx context.Context, leaseID string) pilotAccessLease {
	p.t.Helper()
	var lease pilotAccessLease
	p.adminJSON(ctx, http.MethodPost, "/v1/access-leases/"+url.PathEscape(leaseID)+"/revoke", nil, &lease)
	return lease
}

func (p *pilotAPI) accessLeaseState(ctx context.Context, leaseID string) string {
	p.t.Helper()
	var lease struct {
		State string `json:"state"`
	}
	p.jsonRequest(ctx, http.MethodGet, "/v1/access-leases/"+url.PathEscape(leaseID), p.admin, nil, "", http.StatusOK, &lease)
	return lease.State
}

// assertSysboxTopologyGone mirrors the retired single-host destroy-gate topology-check
// pattern: after the Sandbox is destroyed the Sysbox topology HCL must 404. The
// topology name is computed deterministically from the Sandbox ID and generation
// (the same identity the sysbox provider uses in PrepareProvision) rather than
// re-parsing the operation external_id. It is a no-op unless CYBERFIELD_SYSBOX_URL
// and SYSBOX_API_TOKEN are both set.
func (p *pilotAPI) assertSysboxTopologyGone(ctx context.Context, sandboxID string, generation int64) {
	p.t.Helper()
	sysboxURL := strings.TrimRight(os.Getenv("CYBERFIELD_SYSBOX_HEALTH_URL"), "/")
	sysboxToken := os.Getenv("CYBERFIELD_SYSBOX_TOKEN")
	if sysboxURL == "" || sysboxToken == "" {
		return
	}
	topology := pilotTopologyName(sandboxID, generation)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sysboxURL+"/v1/topologies/"+url.PathEscape(topology)+"/hcl", nil)
	require.NoError(p.t, err)
	req.Header.Set("Authorization", "Bearer "+sysboxToken)
	resp, err := p.client.Do(req)
	require.NoError(p.t, err)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	require.Equal(p.t, http.StatusNotFound, resp.StatusCode, "Sysbox topology %s should be gone: %s", topology, strings.TrimSpace(string(raw)))
}
