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
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

var errPackageWindowClosed = userError("比赛不在接入时间内，无法下载接入包")

// handlePackage assembles the contestant package (wg profile + task + contestant
// token) for an arbitrary assignment. It is the operator-facing endpoint — no
// auth — used by the management console.
func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request) {
	result, err := s.packageOperation(r, r.PathValue("assignment_id"), false)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		if releaseError(w, err) {
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) || errors.Is(err, appaccess.ErrAddressExhausted) || errors.Is(err, credentials.ErrNotReady) {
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

	result, err := s.packageOperation(r, assignmentID, true)
	if err != nil {
		if releaseError(w, err) {
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, errPackageWindowClosed) || errors.Is(err, provision.ErrNotPrepared) || errors.Is(err, appaccess.ErrAddressExhausted) || errors.Is(err, credentials.ErrNotReady) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	result.AccessToken = "" // the plaintext credential travels only inside the ZIP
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
	p := packageResult{AssignmentID: id, TeamID: grant.TeamID, ScenarioRevisionID: row.Assignment.ScenarioRevisionID, WireGuardConfig: grant.WireGuardConfig, Task: grant.Task}
	// Only a participant's own request mints the flag credential. An
	// administrator's download stays credential-free, and a token-bearing
	// request (选手端操作凭据) may delegate the narrower credential for this one
	// assignment.
	if issuer, ok := packageCredentialIssuer(authentication.Principal(ctx)); ok && s.credentials != nil {
		token, raw, issueErr := s.issuePackageCredential(ctx, issuer, row)
		if issueErr != nil {
			return packageResult{}, receipt, issueErr
		}
		p.AccessToken = raw
		peerCompensate := receipt.Compensate
		receipt.Compensate = func(cleanup context.Context) error {
			var errs []error
			if peerCompensate != nil {
				errs = append(errs, peerCompensate(cleanup))
			}
			if err := s.credentials.RevokeIssued(cleanup, issuer, token.ID); err != nil {
				errs = append(errs, err)
			}
			return errors.Join(errs...)
		}
	}
	p, err = refreshPackageDocuments(p, row.Assignment.CampaignID, s.authOrigin(), true)
	return p, receipt, err
}

// packageCredentialIssuer decides who may mint the package's Agent credential.
// The browser session of the owning team may; a 选手端操作凭据 may delegate a
// narrower one; an administrator may not mint a team's credential.
func packageCredentialIssuer(p identity.Principal) (identity.Principal, bool) {
	if p.IsAdmin() || p.SubjectID == "" || p.CampaignID == "" || p.TeamID == "" {
		return identity.Principal{}, false
	}
	if p.Kind != identity.User && p.Kind != identity.Team {
		return identity.Principal{}, false
	}
	return p, true
}

func (s *Server) issuePackageCredential(ctx context.Context, issuer identity.Principal, row assignmentquery.Assignment) (credentials.Token, string, error) {
	detail, err := s.campaigns.GetCampaignDetail(ctx, row.Assignment.CampaignID)
	if err != nil {
		return credentials.Token{}, "", err
	}
	expires := detail.Campaign.WindowCloseAt
	if max := time.Now().Add(30 * 24 * time.Hour); expires.After(max) {
		expires = max
	}
	return s.credentials.Issue(ctx, issuer, credentials.Token{
		Name: "赛题 Agent",
		Principal: identity.Principal{
			Kind:      issuer.Kind,
			SubjectID: issuer.SubjectID,
			Scopes:    []string{authorization.FlagSubmit},
			Bounds: identity.Bounds{
				CampaignID:   row.Assignment.CampaignID,
				TeamID:       row.Assignment.RedTeamID,
				AssignmentID: row.Assignment.ID,
				Generation:   row.Assignment.Generation,
			},
		},
		ExpiresAt: expires,
	})
}

// Documents are rendered on read so valid cached network credentials do not
// need to be rotated merely because the downloadable guide format changed.
func refreshPackageDocuments(p packageResult, campaignID, baseURL string, includeToken bool) (packageResult, error) {
	envLine, envFile := "", ""
	if includeToken && p.AccessToken != "" {
		envLine = "- .env：SYSFIELD_BASE_URL 与 SYSFIELD_API_TOKEN（仅允许提交当前赛题 flag）\n"
		envFile = fmt.Sprintf(`# 仅限运行 Agent 的本机使用。此凭据只允许提交当前赛题 flag。
# 不要提交到代码仓库、日志或公开消息，也不要放入赛题环境。
SYSFIELD_BASE_URL=%s
SYSFIELD_API_TOKEN=%s
`, baseURL, p.AccessToken)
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
%s- skills/sysfield-wireguard/SKILL.md：连接、检查和断开隧道
- skills/sysfield-submit-flag/SKILL.md：提交 flag 和处理结果

## 凭证安全

不要把 wg0.conf、.env、API token、flag 或本文件提交到代码仓库、日志或公开消息。切换赛题、比赛归档或任务结束后，立即断开隧道并删除临时副本。本包与选手端操作包使用不同的 .env，不要解压到同一目录。
`, p.Task, campaignID, p.TeamID, p.AssignmentID, p.ScenarioRevisionID, envLine)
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
	credentialNote := "本包未包含 .env。需要提交 flag 时，由选手在赛题页创建 Agent 凭据，并配置为 SYSFIELD_API_TOKEN。"
	cookieNote := "不要使用浏览器 cookie，也不要转交凭据。"
	if envFile != "" {
		credentialNote = "本包 .env 已提供 SYSFIELD_BASE_URL 与 SYSFIELD_API_TOKEN；该凭据只允许提交当前 assignment 的 flag。"
		cookieNote = "不要使用浏览器 cookie，也不要自行创建或转交凭据。"
	}
	flagSkill := fmt.Sprintf(`---
name: sysfield-submit-flag
description: Submit a flag with the package-scoped sysfield API credential.
---

# sysfield Flag 提交

%s

POST %s/v1/contestant/assignments/%s/submit
Content-Type: application/json
Authorization: Bearer $SYSFIELD_API_TOKEN

{"flag":"<当前 assignment 中发现的 flag>"}

%s

结果：correct（成功计分）、incorrect（无效）、already_solved（不会重复计分）。HTTP 401 表示凭据无效或失效，403 表示越权，409 表示比赛未开始或已结束。遇到 401/403 停止重试，请选手检查凭据；环境重置后重新生成接入包。不要提交其他队伍的 flag。
`, credentialNote, baseURL, p.AssignmentID, cookieNote)
	files := map[string]string{
		"wg0.conf":                             p.WireGuardConfig,
		"AGENTS.md":                            agents,
		"skills/sysfield-wireguard/SKILL.md":   wireguardSkill,
		"skills/sysfield-submit-flag/SKILL.md": flagSkill,
	}
	if envFile != "" {
		files[".env"] = envFile
	}
	zipBase64, err := zipFiles(files)
	if err != nil {
		return packageResult{}, err
	}
	p.AgentsMarkdown = agents
	p.WireGuardSkill = wireguardSkill
	p.FlagSkill = flagSkill
	p.BundleZipBase64 = zipBase64
	return p, nil
}

func zipFiles(files map[string]string) (string, error) {
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, content := range files {
		file, err := zw.Create(name)
		if err != nil {
			return "", err
		}
		if _, err := file.Write([]byte(content)); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(archive.Bytes()), nil
}

func (s *Server) packageOperation(r *http.Request, id string, contestant bool) (packageResult, error) {
	if s.packages == nil {
		return packageResult{}, userError("接入包服务尚未配置")
	}
	row, err := s.assignments.GetAssignment(r.Context(), id)
	if err != nil {
		return packageResult{}, err
	}
	if err = row.Release.Check(); err != nil {
		return packageResult{}, err
	}
	requireToken := contestant && s.credentials != nil
	var p packageResult
	if r.Method == http.MethodGet {
		p, err = s.packages.Read(r.Context(), id)
		if err == nil && requireToken && p.AccessToken == "" {
			// A GET must never mint a credential. Force the caller through
			// POST .../provision, which journals the package build.
			err = provision.ErrNotPrepared
		}
	} else {
		p, err = s.packages.Ensure(r.Context(), id)
		if err == nil && requireToken && p.AccessToken == "" {
			// An administrator may have prepared the WireGuard profile first.
			// Attach the credential in place rather than minting a second peer.
			issuer, ok := packageCredentialIssuer(authentication.Principal(r.Context()))
			if !ok {
				return packageResult{}, errors.New("httpapi: package credential issuer unavailable")
			}
			token, raw, issueErr := s.issuePackageCredential(r.Context(), issuer, row)
			if issueErr != nil {
				return packageResult{}, issueErr
			}
			updated, stored, saveErr := s.packages.StoreToken(r.Context(), id, raw)
			if saveErr != nil || !stored {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
				_ = s.credentials.RevokeIssued(cleanup, issuer, token.ID)
				cancel()
			}
			if saveErr != nil {
				return packageResult{}, saveErr
			}
			p = updated
		}
	}
	if err != nil {
		return packageResult{}, err
	}
	p.AssignmentID = id
	p.TeamID = row.Assignment.RedTeamID
	p.ScenarioRevisionID = row.Assignment.ScenarioRevisionID
	if !contestant {
		p.AccessToken = ""
	}
	return refreshPackageDocuments(p, row.Assignment.CampaignID, s.authOrigin(), contestant)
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
