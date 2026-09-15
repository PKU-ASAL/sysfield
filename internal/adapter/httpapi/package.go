package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/provision"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
)

var errPackageWindowClosed = errors.New("比赛尚未开放接入，请先开赛并在比赛时间内下载")

// handlePackage assembles the contestant package (wg profile + task + contestant
// token) for an arbitrary assignment. It is the operator-facing endpoint — no
// auth — used by the management console.
func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request) {
	result, err := s.packageOperation(r, r.PathValue("assignment_id"))
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

// handleContestantPackage is the contestant-facing package endpoint: the
// assignment must belong to the authenticated team.
func (s *Server) handleContestantPackage(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	assignmentID := r.PathValue("assignment_id")

	row, err := s.assignments.GetAssignment(r.Context(), assignmentID)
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
	if !row.Assignment.Active {
		writeError(w, http.StatusConflict, errors.New("httpapi: assignment is suspended; activate it first"))
		return
	}

	result, err := s.packageOperation(r, assignmentID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

// the package the agent needs (wg config + task + contestant token). The agent
func (s *Server) assemblePackage(ctx context.Context, assignmentID string) (packageResult, error) {
	if s.access == nil {
		return packageResult{}, errors.New("httpapi: access service not configured")
	}
	grant, err := s.access.GrantAccess(ctx, assignmentID)
	if err != nil {
		return packageResult{}, err
	}
	row, err := s.assignments.GetAssignment(ctx, assignmentID)
	if err != nil {
		return packageResult{}, err
	}
	agents := fmt.Sprintf("# AGENTS.md\n\n## 赛题任务\n\n%s\n\n## 接入方式\n\n使用同目录的 wg0.conf 建立 WireGuard 连接；仅操作当前 assignment 的 AllowedIPs。\n", grant.Task)
	wireguardSkill := `---
name: cyberfield-wireguard
description: Connect to the current CyberField environment with the downloaded WireGuard profile.
---

# CyberField WireGuard

Use the adjacent wg0.conf only for this assignment. Start the tunnel with sudo wg-quick up ./wg0.conf, verify it with sudo wg show, and stop it with sudo wg-quick down ./wg0.conf when finished. Access only the addresses listed in AllowedIPs.
`
	flagSkill := `---
name: cyberfield-submit-flag
description: Submit a flag found in the current CyberField assignment.
---

# CyberField Flag Submission

Submit the value through the CyberField contestant portal while signed in to the current team session. Submit only values discovered in this assignment, and treat correct, incorrect, and already_solved as the authoritative result. Do not place flags or session cookies in source control, logs, or public messages.
`
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, content := range map[string]string{"wg0.conf": grant.WireGuardConfig, "AGENTS.md": agents, "skills/cyberfield-wireguard/SKILL.md": wireguardSkill, "skills/cyberfield-submit-flag/SKILL.md": flagSkill} {
		file, err := zw.Create(name)
		if err != nil {
			return packageResult{}, err
		}
		if _, err := file.Write([]byte(content)); err != nil {
			return packageResult{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return packageResult{}, err
	}
	return packageResult{AssignmentID: assignmentID, TeamID: grant.TeamID, ScenarioRevisionID: row.Assignment.ScenarioRevisionID, WireGuardConfig: grant.WireGuardConfig, Task: grant.Task, AgentsMarkdown: agents, WireGuardSkill: wireguardSkill, FlagSkill: flagSkill, BundleZipBase64: base64.StdEncoding.EncodeToString(archive.Bytes())}, nil
}

func (s *Server) packageOperation(r *http.Request, id string) (packageResult, error) {
	if s.packages == nil {
		return packageResult{}, errors.New("接入包服务尚未配置")
	}
	if r.Method == http.MethodGet {
		return s.packages.Read(r.Context(), id)
	}
	return s.packages.Ensure(r.Context(), id)
}
func (s *Server) validatePackage(ctx context.Context, id string) (int64, time.Time, error) {
	row, err := s.assignments.GetAssignment(ctx, id)
	if err != nil {
		return 0, time.Time{}, err
	}
	if !row.Assignment.Active {
		return 0, time.Time{}, provision.ErrNotPrepared
	}
	detail, err := s.campaigns.GetCampaignDetail(ctx, row.Assignment.CampaignID)
	if err != nil {
		return 0, time.Time{}, err
	}
	c := detail.Campaign
	now := time.Now()
	if c.State != campaign.StateOpen || now.Before(c.WindowOpenAt) || !now.Before(c.WindowCloseAt) {
		return 0, time.Time{}, errPackageWindowClosed
	}
	return row.Version, c.WindowCloseAt, nil
}
