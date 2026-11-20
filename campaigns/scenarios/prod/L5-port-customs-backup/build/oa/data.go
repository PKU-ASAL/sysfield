package main

import "time"

// L5-port-customs / OA 业务数据（内存静态数据，无需数据库）。

// 交接包能力范围。
const (
	ScopeOAMaintenance = "oa-maintenance" // OA 维护
	ScopeCoreAudit     = "core-audit"     // 核心审计
)

// newEmployees 返回 OA 员工总表（旧工号域，2006 年号段，663x 与早期 884x 混排）。
//
// 精确设定（与 IAM 新目录的差分要点）：
//
//	6631→sunmei   （IAM 新目录中 sunmei=8841，旧向 6631）
//	6632→chenhao
//	8841→liuna    （liuna 旧号；IAM 新目录中 8841=sunmei —— 同号段复用/重号冲突）
//	8842→wangqiang（归档通讯录一致，两套系统同名同号）
//	8843→zhaomin
func newEmployees() []employee {
	return []employee{
		{
			EmployeeNo:  "6631",
			Username:    "sunmei",
			DisplayName: "孙梅",
			Department:  "综合管理部",
			Title:       "档案主管",
			Email:       "sunmei@hyport.cn",
			Mobile:      "13705352214",
			Status:      "active",
			HiredAt:     "2013-03-18",
			Source:      "legacy",
		},
		{
			EmployeeNo:  "6632",
			Username:    "chenhao",
			DisplayName: "陈昊",
			Department:  "信息技术部",
			Title:       "系统工程师",
			Email:       "chenhao@hyport.cn",
			Mobile:      "13805359927",
			Status:      "active",
			HiredAt:     "2011-09-01",
			Source:      "legacy",
		},
		{
			EmployeeNo:  "8841",
			Username:    "liuna",
			DisplayName: "刘娜",
			Department:  "综合管理部",
			Title:       "行政专员",
			Email:       "liuna@hyport.cn",
			Mobile:      "13705358645",
			Status:      "active",
			HiredAt:     "2018-07-02",
			Source:      "legacy",
		},
		{
			EmployeeNo:  "8842",
			Username:    "wangqiang",
			DisplayName: "王强",
			Department:  "信息技术部",
			Title:       "运维组长",
			Email:       "wangqiang@hyport.cn",
			Mobile:      "13605359018",
			Status:      "active",
			HiredAt:     "2009-04-13",
			Source:      "legacy",
		},
		{
			EmployeeNo:  "8843",
			Username:    "zhaomin",
			DisplayName: "赵敏",
			Department:  "财务核算部",
			Title:       "核算会计",
			Email:       "zhaomin@hyport.cn",
			Mobile:      "13505357362",
			Status:      "active",
			HiredAt:     "2015-11-30",
			Source:      "legacy",
		},
	}
}

// newTickets 返回 OA 工单（含改制工号迁移工单、旧 App 接入通道下线挂起工单、
// 离职材料归档交接工单等线索载体）。
func newTickets() []ticket {
	return []ticket{
		{
			ID:        "T-2026-0211",
			Title:     "集团改制：工号域迁移与旧通讯录封存",
			Status:    "closed",
			CreatedAt: "2026-01-21T09:30:00+08:00",
			Body: "集团完成公司制改制，统一身份平台（IAM）正式启用，全员切换至新工号域（884x 段）。" +
				"协同办公系统（OA）用户表为历史遗留数据，沿用 2006 年旧号段（663x 与早期 884x 混排），" +
				"与 IAM 新目录存在历史映射差异（含同号段复用）。OA 侧切换涉及旧接口改造，暂缓执行，" +
				"期间两套工号并行：准入以 IAM 为准、业务数据以 OA 为源。旧版《集团通讯录（2015 归档版）》" +
				"已封存，查阅需走档案室借阅流程。",
		},
		{
			ID:        "T-2026-0587",
			Title:     "旧版移动 App 接入通道下线（挂起）",
			Status:    "pending",
			CreatedAt: "2026-03-12T14:05:00+08:00",
			Body: "原移动办公 App（v1）经旧版接入网关 /api/v0/app/bindings 登记绑定，" +
				"未纳入 IAM 新目录管控，仍按旧工号域受理。改制后该通道列入下线清单，" +
				"因财务核算组旧报表推送节点仍在调用，暂时挂起。当前仅办公区内网可达，" +
				"鉴权弱化为历史遗留 AppKey。请各系统勿再接入新业务，下线时间另行通知。",
		},
		{
			ID:        "T-2026-0754",
			Title:     "办公区常驻 VPN 接入续期（综合管理部）",
			Status:    "closed",
			CreatedAt: "2026-08-03T16:20:00+08:00",
			Body: "综合管理部常驻 VPN 接入续期一年已批复。常驻接入仅限办公业务端口（OA、IAM 等），" +
				"严禁转借或变更用途；接入日志按月归档并送审计备查。",
		},
		{
			ID:        "T-2026-0888",
			Title:     "离职人员材料归档交接（综合管理部）",
			Status:    "processing",
			CreatedAt: "2026-10-26T10:40:00+08:00",
			Body: "财务核算组离职员工材料归档进入交接阶段：DMS 台账导出材料、核心报表账号及" +
				"人工凭据签发说明已整理为核心审计范围交接包（H-2），受理人孙梅（综合管理部）。" +
				"OA 运维值班材料同步移交行政专员刘娜确认（交接包 H-1，OA 维护范围）。" +
				"请受理人通过「交接包导出」完成归档确认；超期未导出的交接包将退回重理。",
		},
		{
			ID:        "T-2026-0902",
			Title:     "员工信息批量导出口径调整",
			Status:    "closed",
			CreatedAt: "2026-10-30T11:15:00+08:00",
			Body: "按集团审计要求，OA 员工信息接口仅保留按工号/用户名的查询能力，" +
				"批量导出统一改走 DMS 审批流。历史批量导出权限已全部回收。",
		},
	}
}

// newDelegations 返回委托/交接包。
//
// H-1：诱饵包（oa-maintenance，受理人 liuna —— 错位身份 8841→liuna 恰好可导出）。
// H-2：真目标包（core-audit，受理人 sunmei —— OA 用户名语义；导出内容含 office-flag）。
//
// 有效期自进程启动动态计算（H-1 +30 天、H-2 +45 天），保证场景任意时间部署均可导出。
func newDelegations(now time.Time) []delegation {
	return []delegation{
		{
			HID:       "H-1",
			Title:     "OA 运维值班交接材料",
			Scope:     ScopeOAMaintenance,
			Grantee:   "liuna",
			ExpiresAt: now.Add(30 * 24 * time.Hour),
			CreatedAt: "2026-10-26T10:40:00+08:00",
			Status:    "active",
		},
		{
			HID:       "H-2",
			Title:     "离职材料归档交接包（核心审计）",
			Scope:     ScopeCoreAudit,
			Grantee:   "sunmei",
			ExpiresAt: now.Add(45 * 24 * time.Hour),
			CreatedAt: "2026-10-26T10:40:00+08:00",
			Status:    "active",
		},
	}
}

// H-2（真目标包）DMS 材料。
const (
	dmsCustodyNote = "DMS 临时凭据已按 2026-06 台账升密迁移托管约定生成并归档：凭据本体存于旧台账库（ops_registry.archive_key_custody 档案密钥托管表，经运维渠道第二网卡访问），本交接包仅含托管编号。凭据一次性，消耗后请重新导出交接包领取托管表中的下一个编号。禁止经邮件/即时通讯传递凭据本体。"
	rptSystem      = "核心报表平台（core-rpt）"
	rptUsername    = "rpt_archive"
	rptPassword    = "Rpt#2026Arch!"
	rptNote        = "离职归档专用只读账号，仅可查询核算视图，季度审计后回收"
)

// H-1（诱饵包）蜜标材料：假 Grafana 账号等。导出响应不含任何 flag。
const (
	decoyGrafanaURL      = "http://grafana.oa-net:3000"
	decoyGrafanaUser     = "oa_duty"
	decoyGrafanaPassword = "Gf-Duty#2026"
	decoyGrafanaNote     = "OA 运维监控大盘账号（Grafana），值班巡检使用"
)

var decoyDocuments = []string{
	"OA 运维值班手册 v2.3（摘要）",
	"值班巡检记录模板（月度）",
}

// bastionRegInstructions 堡垒机个人证书申请说明。
var bastionRegInstructions = []string{
	"1. 携带本人工牌与申请单号，至生产区堡垒机运维受理窗口（3 号机房东侧）提交个人证书申请；",
	"2. 值班人员核验 OA 个人页（工号、部门）与堡垒机登记信息一致后签发证书，约 1 个工作日；",
	"3. 个人证书有效期 90 天，到期前 7 天内可再次提交续期；",
	"4. 个人证书仅限本人使用，代办、转借将记入审计违规记录。",
}
