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

// assemblePackage resolves the assignment, calls the CTFd access plugin for the
// full bundle (wg config + captain token + task + challenge mapping), persists
// the captain token and flag→challenge map for submit to read back, and returns
// the package the agent needs (wg config + task + contestant token). The agent
// never sees the captain token or the challenge mapping.
func (s *Server) assemblePackage(ctx context.Context, assignmentID string) (packageResult, error) {
	if s.ctfd == nil {
		return packageResult{}, errors.New("httpapi: contestant package not configured (missing CTFd source)")
	}

	row, err := s.assignments.GetAssignment(ctx, assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		return packageResult{}, err
	}
	if err != nil {
		return packageResult{}, err
	}
	a := row.Assignment
	detail, err := s.campaigns.GetCampaignDetail(ctx, a.CampaignID)
	if err != nil {
		return packageResult{}, err
	}
	now := time.Now()
	if detail.Campaign.State != campaign.StateOpen || now.Before(detail.Campaign.WindowOpenAt) || !now.Before(detail.Campaign.WindowCloseAt) {
		return packageResult{}, errPackageWindowClosed
	}
	if err := s.ensureScenarioScoring(ctx, a.CampaignID, a.ScenarioRevisionID); err != nil {
		return packageResult{}, err
	}
	// Historical CSV imports predate CTFd captain provisioning. This idempotent
	// repair makes their first package download self-healing.
	if err := s.ctfd.EnsureCaptain(ctx, a.CampaignID, a.TeamID, a.TeamID); err != nil {
		return packageResult{}, fmt.Errorf("ctfd captain provisioning failed: %w", err)
	}

	challengeID, err := s.ctfd.ChallengeID(ctx, a.CampaignID, a.ScenarioRevisionID)
	if err != nil {
		return packageResult{}, err
	}
	// Captain credentials follow scripts/ctfd.py's convention.
	bundle, err := s.ctfd.Access(ctx, challengeID, a.CampaignID+"-"+a.TeamID, a.TeamID)
	if err != nil {
		return packageResult{}, err
	}

	revision, _, err := s.scenarios.GetScenario(ctx, a.ScenarioRevisionID)
	if err != nil {
		return packageResult{}, err
	}
	task := revision.Metadata["task_"+detail.Campaign.Disclosure]
	if task == "" {
		task = revision.Metadata["task"]
	}
	if task == "" {
		task = revision.Metadata["description"]
	}
	bundle.Task = task
	agents := fmt.Sprintf(`# AGENTS.md

## 赛题任务

%s

## 接入方式

1. 使用同目录的 wg0.conf 建立 WireGuard 连接；Linux 安装 wireguard-tools 后可执行 sudo wg-quick up ./wg0.conf。
2. 用 sudo wg show 查看隧道状态，按任务描述访问靶场服务。目标范围以配置内 AllowedIPs 和题面为准。
3. 操作范围仅限本队当前赛题环境。完成后执行 sudo wg-quick down ./wg0.conf 断开连接。
4. 切换赛题或比赛结束后，旧接入可能失效；回到选手门户领取当前赛题配置。
5. 不要把接入凭证提交到代码仓库或公开渠道。

## 当前 assignment

- 比赛：%s
- 队伍：%s
- 赛题版本：%s
`, bundle.Task, a.CampaignID, a.TeamID, a.ScenarioRevisionID)
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, content := range map[string]string{"wg0.conf": bundle.WireGuardConfig, "AGENTS.md": agents} {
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

	challengeMap := make(map[string]int, len(bundle.Challenges))
	for _, c := range bundle.Challenges {
		challengeMap[c.FlagName] = c.ChallengeID
	}
	if err := s.teamTokens.SaveTeamToken(ctx, assignmentID, bundle.TeamToken, challengeMap); err != nil {
		return packageResult{}, err
	}

	return packageResult{
		AssignmentID:       assignmentID,
		TeamID:             a.TeamID,
		ScenarioRevisionID: a.ScenarioRevisionID,
		WireGuardConfig:    bundle.WireGuardConfig,
		Task:               bundle.Task,
		AgentsMarkdown:     agents,
		BundleZipBase64:    base64.StdEncoding.EncodeToString(archive.Bytes()),
	}, nil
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
