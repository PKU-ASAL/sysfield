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
- skills/cyberfield-wireguard/SKILL.md：连接、检查和断开隧道
- skills/cyberfield-submit-flag/SKILL.md：提交 flag 和处理结果

## 凭证安全

不要把 wg0.conf、队伍 session cookie、flag 或本文件提交到代码仓库、日志或公开消息。切换赛题、比赛归档或任务结束后，立即断开隧道并删除临时副本。
`, grant.Task, a.CampaignID, a.TeamID, assignmentID, a.ScenarioRevisionID)
	wireguardSkill := ---
name: cyberfield-wireguard
description: Connect to the current CyberField assignment with its downloaded WireGuard profile and stay within the authorized network range.
---

# CyberField WireGuard 接入

## 连接

1. 确认当前目录只有本 assignment 的 wg0.conf，不要使用旧赛题或其他队伍的配置。
2. 检查配置中的 AllowedIPs，它定义了本题允许访问的地址范围。
3. 启动隧道：sudo wg-quick up ./wg0.conf。
4. 检查状态：sudo wg show，确认 latest handshake 和 transfer 正常。
5. 只访问题面和 AllowedIPs 声明的目标；不要扫描范围外地址。
6. 任务结束或切换赛题：sudo wg-quick down ./wg0.conf。

如果连接失败，先检查本机 WireGuard、配置文件权限和 endpoint 连通性；不要修改 AllowedIPs 或私钥来绕过限制。

	flagSkill := ---
name: cyberfield-submit-flag
description: Submit a flag found in the current CyberField assignment through the session-only contestant API.
---

# CyberField Flag 提交

## 请求

使用当前队伍浏览器 session cookie（cyberfield_team_session）调用：

POST /v1/contestant/assignments/{assignment_id}/submit

请求体：

json
{"flag":"<在当前 assignment 中发现的 flag>"}


请求必须指向 AGENTS.md 中的当前 assignment_id。浏览器 session-only 认证不返回也不需要永久 bearer token；不要自行生成 Authorization header。

## 结果

- correct：flag 有效并已锁定本次得分。
- incorrect：flag 不属于当前 assignment，停止猜测并继续分析题目。
- already_solved：该计分项已经成功提交，不会重复计分。
- closed：比赛窗口已关闭，不能继续提交。

不要重复提交同一个 flag，不要尝试其他队伍、其他赛题或环境的 flag。不要把 flag、session cookie 或响应中的敏感信息写入仓库、日志或公开消息。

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
