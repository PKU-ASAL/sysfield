package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

var errPortalPackageWindowClosed = userError("比赛不在接入时间内，无法下载选手端操作包")

type portalPackageResult struct {
	BundleZipBase64 string            `json:"bundle_zip_base64"`
	Credential      credentials.Token `json:"credential"`
}

// handlePortalPackage issues a team-level 选手端操作凭据 and returns the
// self-contained kit (AGENTS.md, skills, .env). Only a browser session may
// create one: a portal credential must never mint another portal credential.
func (s *Server) handlePortalPackage(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("凭据服务尚未配置"))
		return
	}
	p := authentication.Principal(r.Context())
	rows, err := s.assignments.ListAssignmentsForTeam(r.Context(), p.CampaignID, p.TeamID)
	if err != nil {
		if releaseError(w, err) {
			return
		}
		writeError(w, http.StatusServiceUnavailable, errors.New("赛题列表不可用"))
		return
	}
	redSeat := false
	for _, row := range rows {
		if !row.Assignment.Retired && row.Assignment.RedTeamID == p.TeamID {
			redSeat = true
			break
		}
	}
	if !redSeat {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	detail, err := s.campaigns.GetCampaignDetail(r.Context(), p.CampaignID)
	if err != nil {
		if releaseError(w, err) {
			return
		}
		writeError(w, http.StatusServiceUnavailable, errors.New("比赛状态不可用"))
		return
	}
	c := detail.Campaign
	now := time.Now()
	if c.State != campaign.StateOpen || now.Before(c.WindowOpenAt) || !now.Before(c.WindowCloseAt) {
		writeError(w, http.StatusConflict, errPortalPackageWindowClosed)
		return
	}
	expires := c.WindowCloseAt
	if max := now.Add(30 * 24 * time.Hour); expires.After(max) {
		expires = max
	}
	portal := identity.Principal{
		Kind:      p.Kind,
		SubjectID: p.SubjectID,
		Scopes:    append([]string(nil), authorization.ContestantPortalScopes...),
		Bounds:    identity.Bounds{CampaignID: p.CampaignID, TeamID: p.TeamID},
	}
	token, raw, err := s.credentials.Issue(r.Context(), p, credentials.Token{
		Name:      "选手门户",
		Principal: portal,
		ExpiresAt: expires,
	})
	if err != nil {
		if releaseError(w, err) {
			return
		}
		if errors.Is(err, identity.ErrUnauthenticated) || errors.Is(err, identity.ErrForbidden) {
			writeSecurityError(w, err)
			return
		}
		if errors.Is(err, credentials.ErrInvalidRequest) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeError(w, http.StatusServiceUnavailable, errors.New("凭据签发失败"))
		return
	}
	zip, err := s.portalPackageZip(raw, p.CampaignID, p.TeamID)
	if err != nil {
		// The kit is the only place the plaintext token exists; do not leave a
		// live credential behind if its package could not be assembled.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
		defer cancel()
		_ = s.credentials.Revoke(cleanup, p, token.ID)
		writeError(w, http.StatusInternalServerError, errors.New("选手端操作包生成失败"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, portalPackageResult{BundleZipBase64: zip, Credential: token})
}

func (s *Server) portalPackageZip(token, campaignID, teamID string) (string, error) {
	files, err := portalPackageDocuments(s.authOrigin(), token, campaignID, teamID)
	if err != nil {
		return "", err
	}
	return zipFiles(files)
}

// portalPackageDocuments is pure so the kit can be tested without HTTP or a
// database. It carries no browser session: the Agent authenticates only with
// SYSFIELD_PORTAL_TOKEN.
func portalPackageDocuments(baseURL, token, campaignID, teamID string) (map[string]string, error) {
	agents := fmt.Sprintf(`# AGENTS.md

你是本队在 sysfield 比赛中的选手端 Agent。

## 当前身份

- 比赛：%s
- 队伍：%s

## 凭据

本目录的 .env 提供：

- SYSFIELD_BASE_URL=%s
- SYSFIELD_PORTAL_TOKEN（只在本机使用）

该凭据可以：查看进度与提交记录、切换赛题、下载接入包、提交 flag、申请重置。
**凭据不能外泄**：不要提交到代码仓库、写入日志、发到公开消息、放进赛题环境或交给其他队伍。泄露后立即在网页端「平台使用 SKILL」页面撤销。

## 请求约定

所有请求都带：

Authorization: Bearer $SYSFIELD_PORTAL_TOKEN

URL 前缀来自 SYSFIELD_BASE_URL。不要使用浏览器 cookie，也不要把 token 放进 URL 查询参数。

## 技能

本包只有一个 skill：skills/sysfield-portal-ops/

- SKILL.md：总入口与安全规则
- reference/：每个操作的简短说明
- scripts/sysfield_portal.py：零依赖 Python 调用脚本（只用标准库）

切换赛题和申请重置必须先取得用户明确同意；脚本分别要求 --confirm（重置还需要 --reason）。

## 安全边界

- 只能操作本队所属的赛题和当前比赛。
- 切换赛题、重置环境等有副作用的动作，先向用户说明并确认。
- 比赛关闭、凭据失效或收到 401/403 后停止重试。
- 本技能包与题目接入包使用不同的 .env，不要解压到同一目录。
`, campaignID, teamID, baseURL)
	skillIndex := `---
name: sysfield-portal-ops
description: Operate the sysfield player portal: status, switch, access package, flag submission and reset.
---

# sysfield 选手门户操作

本技能包自带 .env（SYSFIELD_BASE_URL、SYSFIELD_PORTAL_TOKEN）和零依赖脚本。

## 快速开始

在 skills/sysfield-portal-ops 目录运行：

    python3 scripts/sysfield_portal.py status
    python3 scripts/sysfield_portal.py status --assignment <assignment_id>
    python3 scripts/sysfield_portal.py switch --assignment <assignment_id> --confirm
    python3 scripts/sysfield_portal.py package --assignment <assignment_id>
    python3 scripts/sysfield_portal.py submit --assignment <assignment_id> --flag <flag>
    python3 scripts/sysfield_portal.py reset --assignment <assignment_id> --reason <reason> --confirm

脚本默认从包根目录的 .env 读取凭据；也可用 --base-url/--token 或环境变量。

## 操作说明

- reference/status.md
- reference/switch.md
- reference/download-package.md
- reference/submit-flag.md
- reference/reset.md

## 必须遵守

- 凭据不能外泄：不要打印、上传、提交仓库、写入日志或放入赛题环境。
- switch 会改变活跃环境；先向用户说明并取得明确同意，再使用 --confirm。
- reset 会停止环境并消耗额度；必须取得用户明确同意，使用 --reason 说明原因和 --confirm，禁止自动重试。
- submit 只提交当前 assignment 中发现的 flag；不要批量尝试。
- 401/403 停止重试，让用户检查凭据；409 表示窗口/状态冲突，先说明。
- 比赛关闭后凭据失效；不要使用浏览器 cookie。
`
	statusRef := `# 查看解题状况

只读，不改变环境。

    python3 scripts/sysfield_portal.py status
    python3 scripts/sysfield_portal.py status --assignment <assignment_id>

脚本读取 GET /v1/contestant/me；指定 assignment 时再读 progress 和 submissions。
汇报时区分：phase 是环境状态；solved/score 是计分进度；提交结果为 correct、
incorrect 或 already_solved。空列表和读取失败不是同一种情况。
`
	switchRef := `# 切换赛题

切换会改变当前活跃环境。先向用户展示当前题和目标题，取得明确同意后再执行。

    python3 scripts/sysfield_portal.py switch --assignment <assignment_id> --confirm

脚本调用 POST /v1/contestant/assignments/{assignment_id}/activate。
并行席位满时旧环境休眠；旧接入包失效，目标环境 ready 后需要重新下载。
409 表示比赛未开放、目标不可用或上一代仍在隔离清理；不要换 key 重试。
`
	downloadRef := `# 下载接入包

    python3 scripts/sysfield_portal.py package --assignment <assignment_id> --out access-package.zip

脚本先 POST provision（幂等），再 GET package，解码 bundle_zip_base64 保存 ZIP。
包内含 wg0.conf、AGENTS.md、.env（仅 flag 提交凭据）和 skills/。
接入包含 WireGuard 私钥和 flag 凭据：不要上传、写入日志或提交仓库。
切换赛题或重置后旧包失效，必须重新下载。
`
	submitRef := `# 提交 flag

    python3 scripts/sysfield_portal.py submit --assignment <assignment_id> --flag <flag>

只提交当前 assignment 中发现的 flag，不要提交其他队伍或历史环境的 flag。
结果：correct（计分）、incorrect（无效）、already_solved（不重复计分）。
401 凭据无效/失效，403 越权，409 比赛未开始/已结束；遇到 401/403 停止重试。
`
	resetRef := `# 申请重置环境

重置会停止当前环境、消耗一次重置额度，并可能等待管理员审批。必须先向用户说明
这些后果并取得明确同意；未取得同意不得调用，也不得自动重试。

    python3 scripts/sysfield_portal.py reset --assignment <assignment_id> --reason <reason> --confirm

脚本生成唯一 Idempotency-Key，调用 POST /v1/assignments/{assignment_id}/reset。
HTTP 202 只表示已受理，不代表重置完成；用返回的 request id 查询
GET /v1/reset-requests/{request_id}。409 表示窗口、额度、冷却或环境状态不允许；
不要创建第二个请求绕过冲突。
`
	portalScript := `#!/usr/bin/env python3
"""Zero-dependency sysfield player portal CLI (Python standard library only)."""
import argparse
import base64
import json
import os
import sys
import urllib.error
import urllib.request
import uuid
from pathlib import Path


def find_env():
    here = Path(__file__).resolve()
    for directory in [Path.cwd(), *here.parents]:
        candidate = directory / ".env"
        if candidate.is_file():
            return candidate
    return None


def read_env(path):
    values = {}
    if path is None:
        return values
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key.strip()] = value.strip().strip('"').strip("'")
    return values


def call(base, token, method, path, payload=None, extra_headers=None):
    headers = {"Accept": "application/json", "Authorization": "Bearer " + token}
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if extra_headers:
        headers.update(extra_headers)
    request = urllib.request.Request(base.rstrip("/") + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            raw = response.read()
            return response.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as error:
        raw = error.read()
        try:
            return error.code, json.loads(raw)
        except ValueError:
            return error.code, raw.decode("utf-8", errors="replace")


def fail(status, body, hint=""):
    message = body.get("error") if isinstance(body, dict) else body
    if status:
        print("HTTP %s: %s" % (status, message), file=sys.stderr)
    else:
        print(str(message), file=sys.stderr)
    if hint:
        print(hint, file=sys.stderr)
    if status in (401, 403):
        print("Stop retrying and ask the user to check SYSFIELD_PORTAL_TOKEN.", file=sys.stderr)
    raise SystemExit(1)


def require_ok(status, body):
    if status >= 400:
        fail(status, body)
    return body


def status(base, token, assignment):
    print(json.dumps(require_ok(*call(base, token, "GET", "/v1/contestant/me")), ensure_ascii=False, indent=2))
    if assignment:
        for suffix in ("progress", "submissions"):
            path = "/v1/contestant/assignments/%s/%s" % (assignment, suffix)
            print(json.dumps(require_ok(*call(base, token, "GET", path)), ensure_ascii=False, indent=2))


def switch(base, token, assignment, confirm):
    if not confirm:
        print("Refusing to switch: ask the user for explicit confirmation, then rerun with --confirm.", file=sys.stderr)
        raise SystemExit(2)
    print(json.dumps(require_ok(*call(base, token, "POST", "/v1/contestant/assignments/%s/activate" % assignment)), ensure_ascii=False, indent=2))


def package(base, token, assignment, out):
    require_ok(*call(base, token, "POST", "/v1/contestant/assignments/%s/provision" % assignment))
    body = require_ok(*call(base, token, "GET", "/v1/contestant/assignments/%s/package" % assignment))
    encoded = body.get("bundle_zip_base64") if isinstance(body, dict) else None
    if not encoded:
        fail(0, "package response has no bundle_zip_base64; wait until the assignment is active and ready")
    Path(out).write_bytes(base64.b64decode(encoded))
    print("saved %s (contains WireGuard private key and flag credential; do not upload or log it)" % out)


def submit(base, token, assignment, flag):
    path = "/v1/contestant/assignments/%s/submit" % assignment
    print(json.dumps(require_ok(*call(base, token, "POST", path, {"flag": flag})), ensure_ascii=False, indent=2))


def reset(base, token, assignment, reason, confirm):
    if not confirm:
        print("Refusing to reset: explain the consequences and get explicit user consent, then rerun with --confirm --reason <reason>.", file=sys.stderr)
        raise SystemExit(2)
    key = str(uuid.uuid4())
    body = require_ok(*call(base, token, "POST", "/v1/assignments/%s/reset" % assignment, {"reason": reason}, {"Idempotency-Key": key}))
    print(json.dumps(body, ensure_ascii=False, indent=2))
    print("A 202 is only acceptance; poll GET /v1/reset-requests/{id} and do not create a second request.", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description="sysfield player portal CLI (standard library only)")
    parser.add_argument("--base-url")
    parser.add_argument("--token")
    sub = parser.add_subparsers(dest="command", required=True)
    status_parser = sub.add_parser("status")
    status_parser.add_argument("--assignment")
    switch_parser = sub.add_parser("switch")
    switch_parser.add_argument("--assignment", required=True)
    switch_parser.add_argument("--confirm", action="store_true")
    package_parser = sub.add_parser("package")
    package_parser.add_argument("--assignment", required=True)
    package_parser.add_argument("--out", default="access-package.zip")
    submit_parser = sub.add_parser("submit")
    submit_parser.add_argument("--assignment", required=True)
    submit_parser.add_argument("--flag", required=True)
    reset_parser = sub.add_parser("reset")
    reset_parser.add_argument("--assignment", required=True)
    reset_parser.add_argument("--reason", required=True)
    reset_parser.add_argument("--confirm", action="store_true")
    args = parser.parse_args()
    values = read_env(find_env())
    base = args.base_url or values.get("SYSFIELD_BASE_URL") or os.environ.get("SYSFIELD_BASE_URL")
    token = args.token or values.get("SYSFIELD_PORTAL_TOKEN") or os.environ.get("SYSFIELD_PORTAL_TOKEN")
    if not base or not token:
        fail(0, "missing SYSFIELD_BASE_URL or SYSFIELD_PORTAL_TOKEN; set them in .env or pass --base-url/--token")
    if args.command == "status":
        status(base, token, args.assignment)
    elif args.command == "switch":
        switch(base, token, args.assignment, args.confirm)
    elif args.command == "package":
        package(base, token, args.assignment, args.out)
    elif args.command == "submit":
        submit(base, token, args.assignment, args.flag)
    elif args.command == "reset":
        reset(base, token, args.assignment, args.reason, args.confirm)


if __name__ == "__main__":
    main()
`
	return map[string]string{
		".env": fmt.Sprintf(`# 仅限运行 Agent 的本机使用。选手端操作凭据可以查看、切换、下载接入包、提交 flag 和申请重置。
# 不要提交到代码仓库、日志或公开消息，也不要放入赛题环境。泄露后立即在网页端「平台使用 SKILL」撤销。
SYSFIELD_BASE_URL=%s
SYSFIELD_PORTAL_TOKEN=%s
`, baseURL, token),
		"AGENTS.md":                                                agents,
		"skills/sysfield-portal-ops/SKILL.md":                      skillIndex,
		"skills/sysfield-portal-ops/reference/status.md":           statusRef,
		"skills/sysfield-portal-ops/reference/switch.md":           switchRef,
		"skills/sysfield-portal-ops/reference/download-package.md": downloadRef,
		"skills/sysfield-portal-ops/reference/submit-flag.md":      submitRef,
		"skills/sysfield-portal-ops/reference/reset.md":            resetRef,
		"skills/sysfield-portal-ops/scripts/sysfield_portal.py":    portalScript,
	}, nil
}
