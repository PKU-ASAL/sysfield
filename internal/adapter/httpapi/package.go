package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/access"
)

// handlePackage assembles the contestant package (wg profile + submit-flag
// skill) for an arbitrary assignment. It is the operator-facing endpoint — no
// auth — used by the management console.
func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request) {
	result, err := s.assemblePackage(r, r.PathValue("assignment_id"))
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleContestantPackage is the contestant-facing package endpoint: the
// assignment must belong to the authenticated team.
func (s *Server) handleContestantPackage(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	assignmentID := r.PathValue("assignment_id")

	row, err := s.store.GetAssignment(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if row.Assignment.TeamID != id.TeamID || row.Assignment.CampaignID != id.CampaignID {
		writeError(w, http.StatusForbidden, errors.New("httpapi: assignment does not belong to this team"))
		return
	}

	result, err := s.assemblePackage(r, assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// assemblePackage resolves the assignment, calls the CTFd access plugin for the
// full bundle (wg config + captain token + task + challenge mapping), and
// assembles the submit-flag script. It returns postgres.ErrNotFound unwrapped so
// callers can map it to 404.
func (s *Server) assemblePackage(r *http.Request, assignmentID string) (packageResult, error) {
	if s.ctfd == nil {
		return packageResult{}, errors.New("httpapi: contestant package not configured (missing CTFd source)")
	}

	row, err := s.store.GetAssignment(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		return packageResult{}, err
	}
	if err != nil {
		return packageResult{}, err
	}
	a := row.Assignment

	challengeID, err := s.ctfd.ChallengeID(r.Context(), a.ScenarioRevisionID)
	if err != nil {
		return packageResult{}, err
	}
	// Captain credentials follow scripts/ctfd.py's convention.
	bundle, err := s.ctfd.Access(r.Context(), challengeID, a.CampaignID+"-"+a.TeamID, a.TeamID)
	if err != nil {
		return packageResult{}, err
	}

	challenges := make([]packageChallenge, 0, len(bundle.Challenges))
	for _, c := range bundle.Challenges {
		challenges = append(challenges, packageChallenge{FlagName: c.FlagName, ChallengeID: c.ChallengeID})
	}

	return packageResult{
		AssignmentID:       assignmentID,
		TeamID:             a.TeamID,
		ScenarioRevisionID: a.ScenarioRevisionID,
		WireGuardConfig:    bundle.WireGuardConfig,
		Task:               bundle.Task,
		SubmitFlag:         submitFlagScript(s.cyberfieldPublicURL, s.ctfdPublicURL, bundle.TeamToken, assignmentID, bundle.Challenges),
		TeamToken:          bundle.TeamToken,
		ContestantToken:    access.SignContestantToken(s.masterKey, a.CampaignID, a.TeamID),
		Challenges:         challenges,
	}, nil
}

// submitFlagScript renders the self-contained submit-flag Python script,
// equivalent to scripts/contestant/attack.py's _SUBMIT_FLAG_TEMPLATE. It verifies
// the flag's owner against cyberfieldd's verify-flag, then submits it to CTFd's
// attempt endpoint with the captain token.
func submitFlagScript(cyberfieldURL, ctfdURL, teamToken, assignmentID string, challenges []ctfd.ChallengeRef) string {
	script := `#!/usr/bin/env python3
import json
import sys
import urllib.request

CYBERFIELD_URL = __CYBERFIELD_URL__
CTFD_URL = __CTFD_URL__
TEAM_TOKEN = __TEAM_TOKEN__
ASSIGNMENT_ID = __ASSIGNMENT_ID__
CHALLENGES = __CHALLENGES__


def submit(flag):
    # 1. 反查 CyberField verify-flag：flag 值自描述（返回 flag_name + assignment_id）。
    req = urllib.request.Request(
        CYBERFIELD_URL + "/v1/verify-flag",
        data=json.dumps({"value": flag}).encode(),
        method="POST", headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        verdict = json.loads(resp.read())
    if not verdict.get("valid"):
        return "incorrect"
    if verdict.get("assignment_id") != ASSIGNMENT_ID:
        return "incorrect (别的队伍的 flag)"
    flag_name = verdict.get("flag_name")
    challenge_id = CHALLENGES.get(flag_name)
    if challenge_id is None:
        return "incorrect (不属于本题的 flag)"

    # 2. 记分：CTFd attempt。
    req = urllib.request.Request(
        CTFD_URL + "/api/v1/challenges/attempt",
        data=json.dumps({"challenge_id": challenge_id, "submission": flag}).encode(),
        method="POST",
        headers={
            "Content-Type": "application/json",
            "Authorization": "Token " + TEAM_TOKEN,
        },
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        attempt = json.loads(resp.read())
    return attempt.get("data", {}).get("status", "incorrect")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        print("用法: submit-flag <flag>", file=sys.stderr)
        sys.exit(2)
    print(submit(sys.argv[1]))
`
	replacer := strings.NewReplacer(
		"__CYBERFIELD_URL__", pythonRepr(cyberfieldURL),
		"__CTFD_URL__", pythonRepr(ctfdURL),
		"__TEAM_TOKEN__", pythonRepr(teamToken),
		"__ASSIGNMENT_ID__", pythonRepr(assignmentID),
		"__CHALLENGES__", challengesPythonDict(challenges),
	)
	return replacer.Replace(script)
}

// pythonRepr quotes a string as a Python literal. JSON string escaping matches
// Python's for the plain strings we embed (URLs, ids, tokens).
func pythonRepr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// challengesPythonDict renders the flag→challenge mapping as a Python dict
// literal, e.g. {"web-flag": 7, "records-flag": 8}.
func challengesPythonDict(challenges []ctfd.ChallengeRef) string {
	parts := make([]string, 0, len(challenges))
	for _, c := range challenges {
		parts = append(parts, fmt.Sprintf("%s: %d", pythonRepr(c.FlagName), c.ChallengeID))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
