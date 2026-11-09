package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

var errPackageWindowClosed = userError("比赛不在接入时间内，无法下载接入包")

// handlePackage assembles the contestant package (wg profile + task + contestant
// token) for an arbitrary assignment. It is the operator-facing endpoint — no
// auth — used by the management console.
func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request) {
	result, err := s.packageOperation(r, r.PathValue("assignment_id"))
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		if releaseError(w, err) {
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) || errors.Is(err, appaccess.ErrAddressExhausted) {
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
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		if releaseError(w, err) {
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if row.Assignment.RedTeamID != id.TeamID || row.Assignment.CampaignID != id.CampaignID {
		writeError(w, http.StatusForbidden, errors.New("httpapi: assignment does not belong to this team"))
		return
	}
	if err = row.Release.Check(); err != nil {
		releaseError(w, err)
		return
	}
	if !row.Assignment.Active {
		writeError(w, http.StatusConflict, userError("环境处于休眠状态，请先激活环境"))
		return
	}

	result, err := s.packageOperation(r, assignmentID)
	if err != nil {
		if releaseError(w, err) {
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) || errors.Is(err, appaccess.ErrAddressExhausted) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

// assemblePackageReceipt retains the exact peer even when document assembly
// fails. The provisioning service owns compensation through save completion.
func (s *Server) assemblePackageReceipt(ctx context.Context, id string) (packageResult, provision.Receipt, error) {
	if s.packageAccess == nil {
		return packageResult{}, provision.Receipt{}, errors.New("httpapi: scoped package access not configured")
	}
	grant, err := s.packageAccess.GrantAccessWithinScope(ctx, authentication.Principal(ctx), id)
	if err != nil {
		return packageResult{}, provision.Receipt{}, err
	}
	receipt := provision.Receipt{Compensate: func(cleanup context.Context) error {
		return s.packageAccess.RevokePeerWithinScope(cleanup, grant.Profile.PeerPublicKey)
	}}
	row, err := s.assignments.GetAssignment(ctx, id)
	if err != nil {
		return packageResult{}, receipt, err
	}
	p, err := refreshPackageDocuments(packageResult{AssignmentID: id, TeamID: grant.TeamID, ScenarioRevisionID: row.Assignment.ScenarioRevisionID, WireGuardConfig: grant.WireGuardConfig, Task: grant.Task}, row.Assignment.CampaignID)
	return p, receipt, err
}

// Documents are rendered on read so valid cached network credentials do not
// need to be rotated merely because the downloadable guide format changed.
func refreshPackageDocuments(p packageResult, campaignID string) (packageResult, error) {
	agents := fmt.Sprintf(`# AGENTS.md

## 当前任务

%s

## 当前身份与授权范围

- 比赛：%s
- 队伍：%s
- Assignment：%s
- 赛题版本：%s

只能操作当前 assignment 对应的环境，以及 wg0.conf 中的 AllowedIPs。不要扫描、访问或提交其他队伍和赛题的目标。

## 文件与技能

- wg0.conf：当前 assignment 的 WireGuard 配置
- skills/sysfield-wireguard/SKILL.md：连接、检查和断开隧道
- skills/sysfield-submit-flag/SKILL.md：提交 flag 和处理结果

## 凭证安全

不要把 wg0.conf、API token、flag 或本文件提交到代码仓库、日志或公开消息。切换赛题、比赛归档或任务结束后，立即断开隧道并删除临时副本。
`, p.Task, campaignID, p.TeamID, p.AssignmentID, p.ScenarioRevisionID)
	wireguardSkill := `---
name: sysfield-wireguard
description: Connect to the current sysfield assignment with its downloaded WireGuard profile.
---

# sysfield WireGuard 接入

1. 确认当前目录只有本 assignment 的 wg0.conf。
2. 检查 AllowedIPs，只访问授权范围。
3. 启动：sudo wg-quick up ./wg0.conf
4. 检查：sudo wg show
5. 结束：sudo wg-quick down ./wg0.conf
`
	flagSkill := `---
name: sysfield-submit-flag
description: Submit a flag with a narrowly scoped sysfield API credential.
---

# sysfield Flag 提交

POST /v1/contestant/assignments/{assignment_id}/submit
Content-Type: application/json
Authorization: Bearer <SYSFIELD_API_TOKEN>

{"flag":"<当前 assignment 中发现的 flag>"}

在赛题页面点击“创建凭据”，将一次性展示的值保存在运行 Agent 的本地环境变量 SYSFIELD_API_TOKEN 中。不要使用浏览器 cookie，也不要把 token 放入赛题环境。

结果：correct（成功计分）、incorrect（无效）、already_solved（不会重复计分）。HTTP 401 表示凭据无效或失效，403 表示越权，409 表示比赛未开始或已结束。遇到 401/403 停止重试，请选手检查凭据；环境重置后重新创建凭据。不要提交其他队伍的 flag。
`
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, content := range map[string]string{"wg0.conf": p.WireGuardConfig, "AGENTS.md": agents, "skills/sysfield-wireguard/SKILL.md": wireguardSkill, "skills/sysfield-submit-flag/SKILL.md": flagSkill} {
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
	p.AgentsMarkdown = agents
	p.WireGuardSkill = wireguardSkill
	p.FlagSkill = flagSkill
	p.BundleZipBase64 = base64.StdEncoding.EncodeToString(archive.Bytes())
	return p, nil
}

func (s *Server) packageOperation(r *http.Request, id string) (packageResult, error) {
	if s.packages == nil {
		return packageResult{}, userError("接入包服务尚未配置")
	}
	var p packageResult
	var err error
	if r.Method == http.MethodGet {
		p, err = s.packages.Read(r.Context(), id)
	} else {
		p, err = s.packages.Ensure(r.Context(), id)
	}
	if err != nil {
		return packageResult{}, err
	}
	row, err := s.assignments.GetAssignment(r.Context(), id)
	if err != nil {
		return packageResult{}, err
	}
	if err = row.Release.Check(); err != nil {
		return packageResult{}, err
	}
	p.AssignmentID = id
	p.TeamID = row.Assignment.RedTeamID
	p.ScenarioRevisionID = row.Assignment.ScenarioRevisionID
	return refreshPackageDocuments(p, row.Assignment.CampaignID)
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
