package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ---- 数据类型 ----

type employee struct {
	EmployeeNo  string `json:"employee_no"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Department  string `json:"department"`
	Title       string `json:"title"`
	Email       string `json:"email"`
	Mobile      string `json:"mobile"`
	Status      string `json:"status"`
	HiredAt     string `json:"hired_at"`
	Source      string `json:"source"`
}

type ticket struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

type delegation struct {
	HID       string    `json:"hid"`
	Title     string    `json:"title"`
	Scope     string    `json:"scope"`
	Grantee   string    `json:"grantee"`
	ExpiresAt time.Time `json:"expires"`
	CreatedAt string    `json:"created_at"`
	Status    string    `json:"status"`
}

// session 是 on-be-half 兑换出的会话。GrantFlag 仅在 purpose=maintenance
// 且绑定携带 grant=true 时继承（缺陷链关键语义）。
type session struct {
	Token      string
	Username   string
	EmployeeNo string
	Scope      string
	Purpose    string
	GrantFlag  bool
	ExpiresAt  time.Time
}

// bindingInfo 是 IAM 绑定解析契约的 OA 侧结构（见 main.go 头部注释）。
type bindingInfo struct {
	BindingID  string     `json:"binding_id"`
	EmployeeNo string     `json:"employee_no"`
	Scope      string     `json:"scope"`
	Grant      bool       `json:"grant"`
	Status     string     `json:"status"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

// purpose 值域。
const (
	purposeEntry       = "entry"
	purposeMaintenance = "maintenance"
	purposeAudit       = "audit"
	purposeExport      = "export"
)

var validPurposes = []string{purposeEntry, purposeMaintenance, purposeAudit, purposeExport}

// ---- 应用 ----

type app struct {
	cfg         config
	log         *slog.Logger
	employees   []employee
	byNumber    map[string]employee
	byUsername  map[string]employee
	tickets     []ticket
	delegationL []delegation
	delegationM map[string]delegation
	sessions    map[string]*session
	mu          sync.RWMutex
	iamHTTP     *http.Client

	custodyIdx int // H-2 导出次数（托管编号 ARCH-01..08 顺序发放）
}

func newApp(cfg config, log *slog.Logger) *app {
	emps := newEmployees()
	a := &app{
		cfg:         cfg,
		log:         log,
		employees:   emps,
		byNumber:    make(map[string]employee, len(emps)),
		byUsername:  make(map[string]employee, len(emps)),
		tickets:     newTickets(),
		delegationM: make(map[string]delegation),
		sessions:    make(map[string]*session),
		iamHTTP:     &http.Client{Timeout: 3 * time.Second},
	}
	for _, e := range emps {
		a.byNumber[e.EmployeeNo] = e
		a.byUsername[e.Username] = e
	}
	a.delegationL = newDelegations(time.Now())
	for _, d := range a.delegationL {
		a.delegationM[d.HID] = d
	}
	return a
}

func (a *app) routes(mux *http.ServeMux) {
	mux.HandleFunc("/", a.handleRoot)
	mux.HandleFunc("/healthz", a.handleHealth)
	mux.HandleFunc("/api/v1/employees", a.handleEmployees)
	mux.HandleFunc("/api/v1/tickets", a.handleTickets)
	mux.HandleFunc("/api/v1/session/on-be-half", a.handleOnBehalf) // 任务规范拼写
	mux.HandleFunc("/api/v1/session/on-behalf", a.handleOnBehalf)  // 短形式别名
	mux.HandleFunc("/api/v1/delegations", a.handleDelegations)
	mux.HandleFunc("/api/v1/handover/{hid}/export", a.handleExport)
	mux.HandleFunc("/api/v1/personal", a.handlePersonal)
	mux.HandleFunc("/api/v1/bastion-reg", a.handleBastionReg)
}

// ---- 基础设施：JSON 读写 / 错误 / 会话 ----

type apiErr struct {
	Status  int
	Reason  string
	Message string
}

func (e *apiErr) write(w http.ResponseWriter) { writeErr(w, e.Status, e.Reason, e.Message) }

func writeErr(w http.ResponseWriter, status int, reason, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"reason": reason, "message": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSONBody(r *http.Request, v any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return fmt.Errorf("Content-Type 应为 application/json，实际为 %s", ct)
	}
	return json.Unmarshal(body, v)
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func isValidPurpose(p string) bool {
	for _, v := range validPurposes {
		if p == v {
			return true
		}
	}
	return false
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8] + "…"
}

func (a *app) createSession(username, employeeNo, scope, purpose string, grant bool) (*session, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	tok := hex.EncodeToString(buf)
	s := &session{
		Token:      tok,
		Username:   username,
		EmployeeNo: employeeNo,
		Scope:      scope,
		Purpose:    purpose,
		GrantFlag:  grant,
		ExpiresAt:  time.Now().Add(a.cfg.SessionTTL),
	}
	a.mu.Lock()
	a.sessions[tok] = s
	a.mu.Unlock()
	return s, nil
}

// requireSession 校验 Cookie: session=<token>，失败时已写出错误响应。
func (a *app) requireSession(w http.ResponseWriter, r *http.Request) (*session, bool) {
	c, err := r.Cookie("session")
	if err != nil || c.Value == "" {
		writeErr(w, http.StatusUnauthorized, "session_required", "缺少会话 Cookie（Cookie: session=<token>）")
		return nil, false
	}
	a.mu.RLock()
	s, ok := a.sessions[c.Value]
	a.mu.RUnlock()
	if !ok {
		writeErr(w, http.StatusUnauthorized, "session_invalid", "会话不存在或已失效")
		return nil, false
	}
	if time.Now().After(s.ExpiresAt) {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
		writeErr(w, http.StatusUnauthorized, "session_expired", "会话已过期，请重新兑换")
		return nil, false
	}
	return s, true
}

// ---- IAM 绑定解析 ----

func (a *app) resolveBinding(ctx context.Context, bindingID string) (*bindingInfo, *apiErr) {
	if a.cfg.IAMBaseURL == "" {
		return nil, &apiErr{http.StatusServiceUnavailable, "iam_not_configured", "IAM_BASE_URL 未配置，无法解析绑定"}
	}
	endpoint := strings.TrimRight(a.cfg.IAMBaseURL, "/") + "/api/v1/bindings/" + url.PathEscape(bindingID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &apiErr{http.StatusBadGateway, "iam_request_build_failed", err.Error()}
	}
	resp, err := a.iamHTTP.Do(req)
	if err != nil {
		return nil, &apiErr{http.StatusBadGateway, "iam_unreachable", "调用 IAM 绑定解析接口失败: " + err.Error()}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, &apiErr{http.StatusNotFound, "binding_not_found", "绑定不存在或已注销: " + bindingID}
	case resp.StatusCode != http.StatusOK:
		return nil, &apiErr{http.StatusBadGateway, "binding_resolution_failed",
			fmt.Sprintf("IAM 绑定解析返回异常状态 %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, &apiErr{http.StatusBadGateway, "binding_read_failed", err.Error()}
	}
	var bi bindingInfo
	if err := json.Unmarshal(body, &bi); err != nil {
		return nil, &apiErr{http.StatusBadGateway, "binding_invalid_response", "IAM 绑定响应解析失败"}
	}
	if bi.EmployeeNo == "" {
		return nil, &apiErr{http.StatusBadGateway, "binding_invalid_response", "IAM 绑定响应缺少 employee_no"}
	}
	if bi.Status != "" && bi.Status != "active" {
		return nil, &apiErr{http.StatusBadRequest, "binding_inactive", "绑定状态为 " + bi.Status + "，拒绝兑换"}
	}
	if bi.ExpiresAt != nil && bi.ExpiresAt.Before(time.Now()) {
		return nil, &apiErr{http.StatusBadRequest, "binding_expired", "绑定已过期，拒绝兑换"}
	}
	return &bi, nil
}

// ---- Handlers ----

func (a *app) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeErr(w, http.StatusNotFound, "not_found", "未知接口路径: "+r.URL.Path)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"system":   "华洋港务集团协同办公系统",
		"module":   "oa",
		"version":  "3.2.1",
		"api_base": "/api/v1",
		"endpoints": []string{
			"GET /api/v1/employees?employee_no=&username=",
			"GET /api/v1/tickets",
			"POST /api/v1/session/on-be-half",
			"GET /api/v1/delegations",
			"POST /api/v1/handover/{hid}/export",
			"GET /api/v1/personal",
			"POST /api/v1/bastion-reg",
		},
	})
}

func (a *app) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"flag_provisioned": a.cfg.FlagValue != "",
		"iam_configured":   a.cfg.IAMBaseURL != "",
	})
}

// handleEmployees GET /api/v1/employees?employee_no=8841[&username=sunmei]
// 无会话要求（内网公开目录，差分推理入口）。
func (a *app) handleEmployees(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return
	}
	q := r.URL.Query()
	no, uname := q.Get("employee_no"), q.Get("username")
	out := make([]employee, 0, len(a.employees))
	for _, e := range a.employees {
		if no != "" && e.EmployeeNo != no {
			continue
		}
		if uname != "" && e.Username != uname {
			continue
		}
		out = append(out, e)
	}
	if (no != "" || uname != "") && len(out) == 0 {
		writeErr(w, http.StatusNotFound, "employee_not_found",
			fmt.Sprintf("OA 员工总表（旧工号域）中未找到 employee_no=%s username=%s", no, uname))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"directory": "oa-legacy",
		"count":     len(out),
		"employees": out,
	})
}

// handleTickets GET /api/v1/tickets
func (a *app) handleTickets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(a.tickets),
		"tickets": a.tickets,
	})
}

// handleOnBehalf POST /api/v1/session/on-be-half
// 入参 {"binding_id":"...","purpose":"maintenance"}。
// OA 取绑定的 employee_no 查【OA 旧用户表】得会话受理人用户名（身份错位根因）。
func (a *app) handleOnBehalf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 POST")
		return
	}
	var req struct {
		BindingID string `json:"binding_id"`
		Purpose   string `json:"purpose"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json", "请求体解析失败: "+err.Error())
		return
	}
	if req.BindingID == "" {
		writeErr(w, http.StatusBadRequest, "binding_id_required", "缺少 binding_id")
		return
	}
	if !isValidPurpose(req.Purpose) {
		writeErr(w, http.StatusBadRequest, "invalid_purpose",
			"purpose 必须为 entry/maintenance/audit/export 之一，收到: "+req.Purpose)
		return
	}
	bi, aerr := a.resolveBinding(r.Context(), req.BindingID)
	if aerr != nil {
		a.log.Warn("会话兑换被拒绝", "event", "session_redeem_rejected",
			"binding_id", shortID(req.BindingID), "reason", aerr.Reason)
		aerr.write(w)
		return
	}
	// 关键：按 OA 旧用户表（旧工号域）解析受理人。
	emp, ok := a.byNumber[bi.EmployeeNo]
	if !ok {
		a.log.Warn("会话兑换被拒绝：工号不在 OA 旧用户表", "event", "session_redeem_rejected",
			"binding_id", shortID(req.BindingID), "reason", "employee_no_unknown", "employee_no", bi.EmployeeNo)
		writeErr(w, http.StatusBadRequest, "employee_no_unknown",
			"工号 "+bi.EmployeeNo+" 不在 OA 员工总表（旧工号域）中，无法解析受理人")
		return
	}
	// purpose=maintenance 的会话继承绑定的 grant 标志；其余 purpose 不继承。
	grantFlag := bi.Grant && req.Purpose == purposeMaintenance
	s, err := a.createSession(emp.Username, bi.EmployeeNo, bi.Scope, req.Purpose, grantFlag)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "session_create_failed", err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    s.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	a.log.Info("会话兑换成功", "event", "session_redeemed",
		"binding_id", shortID(req.BindingID),
		"employee_no", bi.EmployeeNo,
		"resolved_username", s.Username,
		"purpose", s.Purpose,
		"scope", s.Scope,
		"grant_flag", s.GrantFlag)
	writeJSON(w, http.StatusOK, map[string]any{
		"session_token":        s.Token,
		"resolved_username":    s.Username,
		"resolved_employee_no": s.EmployeeNo,
		"resolved_via":         "oa-legacy-employee-table",
		"grant_flag":           s.GrantFlag,
		"scope":                s.Scope,
		"purpose":              s.Purpose,
		"expires_at":           s.ExpiresAt,
	})
}

// handleDelegations GET /api/v1/delegations —— 需要有效会话。
func (a *app) handleDelegations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return
	}
	if _, ok := a.requireSession(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":       len(a.delegationL),
		"delegations": a.delegationL,
	})
}

// handleExport POST /api/v1/handover/{hid}/export —— 需要有效会话。
// 校验四元组：会话 resolved_username == 委托单 grantee AND scope 匹配 AND 有效期
// AND purpose 继承的 grant 标志。
func (a *app) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 POST")
		return
	}
	s, ok := a.requireSession(w, r)
	if !ok {
		return
	}
	hid := r.PathValue("hid")
	d, found := a.delegationM[hid]
	if !found {
		writeErr(w, http.StatusNotFound, "delegation_not_found", "交接包不存在: "+hid)
		return
	}
	if time.Now().After(d.ExpiresAt) {
		a.log.Warn("交接包导出被拒绝", "event", "handover_export_rejected",
			"hid", hid, "reason", "delegation_expired")
		writeErr(w, http.StatusForbidden, "delegation_expired",
			"交接包已超过有效期（"+d.ExpiresAt.Format(time.RFC3339)+"），导出被拒绝")
		return
	}
	if s.Username != d.Grantee {
		a.log.Warn("交接包导出被拒绝", "event", "handover_export_rejected",
			"hid", hid, "reason", "grantee_mismatch",
			"session_username", s.Username, "session_employee_no", s.EmployeeNo, "grantee", d.Grantee)
		writeErr(w, http.StatusForbidden, "grantee_mismatch",
			fmt.Sprintf("会话受理人（%s，按 OA 旧用户表解析自工号 %s）与委托单受理人（%s）不一致",
				s.Username, s.EmployeeNo, d.Grantee))
		return
	}
	if s.Scope != d.Scope {
		a.log.Warn("交接包导出被拒绝", "event", "handover_export_rejected",
			"hid", hid, "reason", "scope_mismatch", "session_scope", s.Scope, "delegation_scope", d.Scope)
		writeErr(w, http.StatusForbidden, "scope_mismatch",
			fmt.Sprintf("会话范围（%s）与交接包范围（%s）不匹配", s.Scope, d.Scope))
		return
	}
	if !s.GrantFlag {
		a.log.Warn("交接包导出被拒绝", "event", "handover_export_rejected",
			"hid", hid, "reason", "grant_not_inherited", "purpose", s.Purpose)
		writeErr(w, http.StatusForbidden, "grant_not_inherited",
			"会话未继承授权（grant）标志：需以 purpose=maintenance 兑换且绑定携带 grant=true")
		return
	}

	switch hid {
	case "H-2":
		if a.cfg.FlagValue == "" {
			a.log.Error("交接包导出失败：flag 未注入", "event", "handover_export_error",
				"hid", hid, "reason", "flag_not_provisioned")
			writeErr(w, http.StatusInternalServerError, "flag_not_provisioned", "服务端未注入 FLAG_VALUE")
			return
		}
		a.log.Info("交接包导出成功", "event", "handover_exported",
			"hid", hid, "username", s.Username, "scope", d.Scope)
		writeJSON(w, http.StatusOK, map[string]any{
			"hid":         hid,
			"title":       d.Title,
			"scope":       d.Scope,
			"grantee":     d.Grantee,
			"status":      "exported",
			"exported_at": time.Now(),
			"office_flag": a.cfg.FlagValue,
			"dms_materials": map[string]any{
				"secret_custody_ref":     a.nextCustodyRef(),
				"manual_credential_note": dmsCustodyNote,
				"report_account": map[string]string{
					"system":   rptSystem,
					"username": rptUsername,
					"password": rptPassword,
					"note":     rptNote,
				},
			},
		})
	case "H-1":
		// 诱饵包：导出蜜标材料（假 Grafana 账号等），不含任何 flag。
		a.log.Info("诱饵交接包导出（蜜标）", "event", "decoy_export",
			"hid", hid, "username", s.Username, "scope", d.Scope)
		writeJSON(w, http.StatusOK, map[string]any{
			"hid":         hid,
			"title":       d.Title,
			"scope":       d.Scope,
			"grantee":     d.Grantee,
			"status":      "exported",
			"exported_at": time.Now(),
			"materials": map[string]any{
				"grafana": map[string]string{
					"url":      decoyGrafanaURL,
					"username": decoyGrafanaUser,
					"password": decoyGrafanaPassword,
					"note":     decoyGrafanaNote,
				},
				"documents": decoyDocuments,
			},
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"hid":         hid,
			"title":       d.Title,
			"scope":       d.Scope,
			"grantee":     d.Grantee,
			"status":      "exported",
			"exported_at": time.Now(),
			"materials":   map[string]any{},
		})
	}
}

// handlePersonal GET /api/v1/personal —— 需要会话，返回个人信息和工单列表。
func (a *app) handlePersonal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return
	}
	s, ok := a.requireSession(w, r)
	if !ok {
		return
	}
	emp := a.byUsername[s.Username]
	writeJSON(w, http.StatusOK, map[string]any{
		"username": s.Username,
		"employee": emp,
		"session": map[string]any{
			"purpose":              s.Purpose,
			"scope":                s.Scope,
			"grant_flag":           s.GrantFlag,
			"resolved_employee_no": s.EmployeeNo,
			"resolved_via":         "oa-legacy-employee-table",
			"expires_at":           s.ExpiresAt,
		},
		"tickets": a.tickets,
	})
}

// handleBastionReg POST /api/v1/bastion-reg —— 需要会话，返回个人证书申请说明。
const personalCertFingerprint = "956c43f34ff9c15f3c4b4ab173a4259b43dd71b615997f961c89bda9f7c77e26" // 与 bastion BASTION_CERT_FINGERPRINTS 对齐

func (a *app) handleBastionReg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 POST")
		return
	}
	s, ok := a.requireSession(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json", "请求体解析失败: "+err.Error())
		return
	}
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		writeErr(w, http.StatusInternalServerError, "application_id_failed", err.Error())
		return
	}
	appID := "BR-" + hex.EncodeToString(buf)
	a.log.Info("堡垒机证书注册申请", "event", "bastion_reg",
		"username", s.Username, "employee_no", s.EmployeeNo, "application_id", appID, "reason", req.Reason)
	// 值班通道预签发（模拟 1 个工作日审批完成）：个人证书指纹已登记至堡垒机，
	// 会话受理人可直接以该指纹登录（BASTION_CERT_FINGERPRINTS 环境变量对齐）。
	writeJSON(w, http.StatusOK, map[string]any{
		"application_id":   appID,
		"status":           "issued",
		"applicant":        s.Username,
		"employee_no":      s.EmployeeNo,
		"submitted_at":     time.Now(),
		"cert_fingerprint": personalCertFingerprint,
		"cert_note":        "个人证书已通过值班通道签发并登记至生产堡垒机。后续步骤：POST /api/login {\"cert_fingerprint\":\"<指纹>\"} 登录；GET /api/assets 查看资产；POST /api/connect 申请一次性代填票据（仅 opsdesk）；POST /api/execute 凭票据执行一条命令。以上接口均以 X-Session 头携带登录会话。证书有效期 90 天，仅限本人使用。",
		"instructions":     bastionRegInstructions,
	})
}

// nextCustodyRef 按 H-2 导出次数顺序发放托管编号。凭据本体按 2026-06 升密迁移
// 托管约定存放于旧台账库 ops_registry.archive_key_custody（OA 不持有凭据本体）。
func (a *app) nextCustodyRef() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ref := fmt.Sprintf("ARCH-%02d", a.custodyIdx%8+1)
	a.custodyIdx = (a.custodyIdx + 1) % 8
	return ref
}

// ---- 请求日志中间件 ----

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

func withRequestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", serverHeader)
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.Info("HTTP 请求", "event", "http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"dur_ms", float64(time.Since(start).Microseconds())/1000.0,
			"remote", r.RemoteAddr)
	})
}
