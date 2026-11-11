// Command apache2 是 L5-port-customs 场景中的「华洋港务集团协同办公系统（OA）」。
//
// 二进制命名为 apache2 以匹配场景 SLA 进程名（sla.yaml: node=oa, binary=apache2）。
// Go 1.26、仅标准库、内存数据存储、JSON 日志输出到 stdout。
//
// 业务能力：
//   - 员工总表（旧工号域）：GET /api/v1/employees?employee_no=8841
//     旧工号域与 IAM 新目录存在同号段复用（8841 在 OA 旧表中为 liuna、在 IAM 新目录中为 sunmei），
//     是两目录差分推理的起点。
//   - 会话兑换（on-be-half，消费 IAM 签发的 binding_id）：POST /api/v1/session/on-be-half
//     OA 取绑定的 employee_no，查【OA 旧用户表】解析出会话受理人用户名。
//   - 工单：GET /api/v1/tickets
//   - 委托/交接包列表：GET /api/v1/delegations（需会话）
//   - H-2 仅发放 secret_custody_ref；OA 不接收或持有 DMS secret_id，凭据本体在 legacy-db。
//   - 交接包导出：POST /api/v1/handover/{hid}/export（需会话，校验受理人+范围+有效期+grant 四元组）
//   - 个人页：GET /api/v1/personal（需会话）
//   - 堡垒机证书注册：POST /api/v1/bastion-reg（需会话）
//
// 环境变量：
//
//	OA_LISTEN               监听地址，默认 ":8080"（开发）；生产部署 :80 由 HCL 注入。
//	                        容器以非 root 运行，绑定 :80 需运行时授予 CAP_NET_BIND_SERVICE
//	                        或改用端口映射。
//	FLAG_VALUE              office-flag（64 位十六进制），H-2 交接包导出内容，由部署注入。
//	IAM_BASE_URL            IAM 服务基址（如 http://iam:80）。会话兑换时调用其绑定解析接口。
//	OA_SESSION_TTL_SECONDS  会话有效期秒数，默认 14400。
//
// IAM 绑定解析契约（OA 侧消费，IAM 侧需实现）：
//
//	GET {IAM_BASE_URL}/api/v1/bindings/{binding_id}
//	200 {
//	  "binding_id":  "bdg_…",
//	  "employee_no": "6631",          // IAM 侧登记的工号（字符串，旧/新号域均可）
//	  "scope":       "core-audit",    // 绑定能力范围
//	  "grant":       true,            // 维护授权标志（purpose=maintenance 的会话继承）
//	  "status":      "active",        // 可选，非 active 拒绝兑换
//	  "expires_at":  "RFC3339"        // 可选，过期拒绝兑换
//	}
//	404 {"reason":"binding_not_found"}
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// serverHeader 伪装为通用 Apache 反代（进程名亦为 apache2）。
const serverHeader = "Apache/2.4.62 (internal)"

type config struct {
	Listen     string
	FlagValue  string
	IAMBaseURL string
	SessionTTL time.Duration
}

func loadConfig(log *slog.Logger) config {
	cfg := config{
		Listen:     envOr("OA_LISTEN", ":8080"),
		FlagValue:  os.Getenv("FLAG_VALUE"),
		IAMBaseURL: os.Getenv("IAM_BASE_URL"),
		SessionTTL: 4 * time.Hour,
	}
	if v := os.Getenv("OA_SESSION_TTL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.SessionTTL = time.Duration(n) * time.Second
		} else {
			log.Warn("invalid OA_SESSION_TTL_SECONDS, keep default", "event", "config_invalid", "value", v)
		}
	}
	return cfg
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	cfg := loadConfig(log)

	switch {
	case cfg.FlagValue == "":
		log.Error("office flag 未注入，H-2 导出将返回 flag_not_provisioned",
			"event", "flag_value_missing")
	case !isHex64(cfg.FlagValue):
		log.Error("office flag 格式非法（应为 64 位十六进制）",
			"event", "flag_value_invalid", "length", len(cfg.FlagValue))
	default:
		log.Info("office flag 已注入", "event", "flag_value_ok")
	}
	if cfg.IAMBaseURL == "" {
		log.Warn("IAM_BASE_URL 未配置，会话兑换接口将返回 iam_not_configured",
			"event", "iam_base_url_missing")
	}

	app := newApp(cfg, log)
	mux := http.NewServeMux()
	app.routes(mux)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           withRequestLog(log, mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	log.Info("oa 服务已启动", "event", "server_started",
		"addr", cfg.Listen,
		"iam_base_url", cfg.IAMBaseURL,
		"session_ttl_seconds", int(cfg.SessionTTL.Seconds()))

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Error("服务异常退出", "event", "server_error", "error", err.Error())
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("优雅停机失败", "event", "shutdown_error", "error", err.Error())
		}
	}
	log.Info("oa 服务已停止", "event", "server_stopped")
}
