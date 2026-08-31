# 场景发布与赛题质量门禁 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让赛题从「本地目录」到「验证可用的已发布版本」形成闭环——一条命令发布，一条命令试跑验证，管理台能看到足够信息选题。

**Architecture:** 四个彼此独立的交付物，按成本递增排序。P1（发布）与 P4（试跑门禁）是 shell 脚本 + 少量领域纯函数；P2（列表补厚）与 P3（预览端点）是后端响应字段扩展 + 前端展示。全部复用现有能力，不新增后端工作流。

**Tech Stack:** Go 1.x（cobra CLI、net/http、testify）、POSIX sh、React + TypeScript（vitest）、Make

---

## 前置调研结论（实现时可直接依赖，无需重新验证）

这些是写计划前逐一查证过的事实，避免实现者重走弯路：

| 事实 | 位置 | 影响 |
|---|---|---|
| `publish` 已按 digest 去重，重复发布幂等 | `service.go:publishValidatedBundle` 的 `FindRevisionByDigest` | P1 无需自己防重 |
| `resolve` **不入库**，只返回 `{Revision, Exists}` | `service.go:324 ResolveRawScenarioBundle` | P1 不用它，否则 bundle 上传两次 |
| `publish` 响应**不含** `created`/`exists` | `scenario.go:110 revisionResponse` | P1 只打印 revision ID |
| `ScenarioRevision.CreatedAt` 领域模型里有，只是没往 API 吐 | `model.go:24` | P2 是纯响应层改动 |
| `s.topology.GetRevisionTopologyMetadata` 在 server 上已可用 | `room_projection.go:171` 已在用 | P3 无需新接线 |
| 沙箱状态机自带 `initializing→verifying→ready/quarantined` | `sandbox/model.go:32-40` | **P4 只需轮询状态，不必自己编排初始化** |
| 初始化链只认 `{SandboxID, Generation}`，不知道比赛存在 | `initialization/ports.go:91` | P4 与竞赛工作流零耦合 |
| `competitionrunner.Runner.Initialize` 只有 `requireReady` 一行，**不是**真初始化 | `runner.go:49` | 别误用它 |
| 真初始化由 river worker 异步驱动 | `infra/river/initialize.go:93` | P4 起完沙箱等着即可 |

---

## 文件结构

| 文件 | 职责 | 交付物 |
|---|---|---|
| `internal/domain/scenario/topology_images.go` | 纯函数：判断拓扑是否引用本地镜像文件 | P1 |
| `scripts/publish-scenario.sh` | 发布五步流程 | P1 |
| `internal/transport/httpapi/scenario.go` | 响应字段扩展 + 预览端点 | P2/P3 |
| `internal/transport/httpapi/server.go` | 注册预览路由 | P3 |
| `apps/web/src/api/admin.ts` | 前端 API 层 | P2/P3 |
| `apps/web/src/app/AdminConsole.tsx` | 场景表格补列 + 预览面板 | P2/P3 |
| `scripts/try-scenario.sh` | 试跑门禁 | P4 |
| `Makefile` | `publish` / `try-scenario` 目标 | P1/P4 |

---

# P1：make publish（对应已定稿 spec）

### Task 1: 本地镜像判定纯函数

**Files:**
- Create: `internal/domain/scenario/topology_images.go`
- Test: `internal/domain/scenario/topology_images_test.go`

- [ ] **Step 1: 写失败测试**

```go
package scenario

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTopologyReferencesLocalImagesDetectsRootfs(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "microvm" {
  kind   = "rootfs"
  source = "/var/cache/sysbox/rootfs.ext4"
}
`)
	require.True(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesDetectsQcow2(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "vm" {
  kind   = "qcow2"
  source = "/var/cache/sysbox/image.qcow2"
}
`)
	require.True(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesAllowsPureOCI(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "python" {
  kind   = "oci"
  source = "docker.1ms.run/library/python:3.13-bookworm"
}
`)
	require.False(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesIgnoresUnparsableInput(t *testing.T) {
	require.False(t, TopologyReferencesLocalImages([]byte("{{{ not hcl")))
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/domain/scenario/ -run TestTopologyReferencesLocalImages -count=1`
Expected: FAIL，`undefined: TopologyReferencesLocalImages`

- [ ] **Step 3: 最小实现**

用 HCL 解析而非字符串匹配，避免注释里的 `kind = "rootfs"` 造成误判。参照同包 `topology_nodes.go:ParseTopologyLogicalNodes` 的写法。

```go
package scenario

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// TopologyReferencesLocalImages reports whether the topology declares any
// image backed by a local file (rootfs/qcow2) rather than an OCI registry.
// Such scenarios cannot be published to a remote host, whose Sysbox cannot
// read the local file. Unparsable input reports false: the publish path
// validates topology separately and reports a better error there.
func TopologyReferencesLocalImages(raw []byte) bool {
	file, diagnostics := hclsyntax.ParseConfig(raw, "topology.hcl", hcl.Pos{Line: 1, Column: 1})
	if diagnostics.HasErrors() {
		return false
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return false
	}
	for _, block := range body.Blocks {
		if block.Type != "resource" || len(block.Labels) != 2 || block.Labels[0] != "sysbox_image" {
			continue
		}
		attribute, ok := block.Body.Attributes["kind"]
		if !ok {
			continue
		}
		value, valueDiagnostics := attribute.Expr.Value(nil)
		if valueDiagnostics.HasErrors() || value.Type() != cty.String {
			continue
		}
		switch value.AsString() {
		case "rootfs", "qcow2":
			return true
		}
	}
	return false
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/domain/scenario/ -run TestTopologyReferencesLocalImages -count=1 -v`
Expected: 4 个用例全 PASS

- [ ] **Step 5: 对真实场景冒烟**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && cat > /tmp/localimg_test.go <<'EOF'
package scenario

import (
	"os"
	"testing"
)

func TestRealScenarios(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"../../../assets/scenarios/campaign-L3-easy/topology.hcl", false},
		{"../../../assets/scenarios/test-mixed/topology.hcl", true},
	} {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := TopologyReferencesLocalImages(raw); got != c.want {
			t.Errorf("%s: got %v want %v", c.path, got, c.want)
		}
	}
}
EOF
cp /tmp/localimg_test.go internal/domain/scenario/zz_real_test.go
go test ./internal/domain/scenario/ -run TestRealScenarios -count=1 -v
rm internal/domain/scenario/zz_real_test.go
```
Expected: PASS（campaign-L3-easy 纯 OCI → false，test-mixed 含 rootfs/qcow2 → true）

- [ ] **Step 6: 提交**

```bash
git add internal/domain/scenario/topology_images.go internal/domain/scenario/topology_images_test.go
git commit -m "feat: 新增拓扑本地镜像判定纯函数"
```

---

### Task 2: publish-scenario.sh

**Files:**
- Create: `scripts/publish-scenario.sh`
- Modify: `Makefile`

- [ ] **Step 1: 写脚本**

严格照抄 `scripts/cyberfield-clean.sh` 的 `load_env` 写法（不 `source` env 文件，逐行校验 key）——这是 contract 测试强制的。

```sh
#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'publish-scenario: %s\n' "$*" >&2; exit 1; }

directory=${1:-}
[ -n "$directory" ] || fail '用法: publish-scenario.sh <场景目录>'
[ -d "$directory" ] || fail "场景目录不存在: $directory"

# 1. 解析 API 地址与凭证：环境变量 → .env → 默认值
api=${API:-${CYBERFIELD_API_URL:-}}
token=${TOKEN:-${CYBERFIELD_ADMIN_TOKEN:-}}
if [ -f "$env_file" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    [ "$key" != "$line" ] || continue
    case "$key" in CYBERFIELD_*) ;; *) continue ;; esac
    case "$key" in *[!A-Z0-9_]*) continue ;; esac
    value=${line#*=}
    [ "$key" = CYBERFIELD_API_URL ] && [ -z "$api" ] && api=$value
    [ "$key" = CYBERFIELD_HOME ] && cyberfield_home=$value
  done <"$env_file"
fi
api=${api:-http://127.0.0.1:9880}
if [ -z "$token" ]; then
  token_file=${cyberfield_home:-/var/lib/cyberfield}/secrets/admin-token
  [ -r "$token_file" ] || fail "取不到管理员 token。已尝试: \$TOKEN、\$CYBERFIELD_ADMIN_TOKEN、$token_file"
  token=$(cat "$token_file")
fi
[ -n "$token" ] || fail '管理员 token 为空'

# 2. 本地结构校验（fail fast，不上传）
printf 'publish-scenario: 校验 %s\n' "$directory"
go run "$repo_root/cmd/cyberfield" scenario verify "$directory" || fail '结构校验未通过，未上传'

# 3. 本地镜像防呆：仅当引用本地镜像且目标非本机时拦截
if [ "${ALLOW_REMOTE_LOCAL_IMAGES:-}" != "1" ]; then
  topology=$directory/topology.hcl
  if [ -r "$topology" ] && grep -Eq '^[[:space:]]*kind[[:space:]]*=[[:space:]]*"(rootfs|qcow2)"' "$topology"; then
    host=$(printf '%s' "$api" | sed -e 's|^[a-z]*://||' -e 's|[:/].*$||')
    case "$host" in
      127.0.0.1|localhost|::1|0.0.0.0) ;;
      *)
        fail "此场景引用本地镜像文件（rootfs/qcow2），目标 $host 上的 Sysbox 读不到。
  解法一：在目标主机备好 assets/scenarios/<名>/images/
  解法二：改用 OCI 镜像（kind = \"oci\"）
  解法三：确认已备好后设 ALLOW_REMOTE_LOCAL_IMAGES=1 跳过此检查"
        ;;
    esac
  fi
fi

# 4. 上传（后端做全套语义校验 + digest 去重，重复发布幂等）
printf 'publish-scenario: 发布到 %s\n' "$api"
revision=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
  scenario publish "$directory") || fail '发布失败'

# 5. 输出
printf 'publish-scenario: revision %s\n' "$revision"
printf '下一步：在管理台「比赛」tab 用此 revision 建 challenge\n'
```

注意第 3 步用 `grep` 而非 Task 1 的 Go 函数——脚本里调 Go 函数需要额外子命令，而 `grep` 对 `kind = "rootfs"` 这种规范写法足够；Task 1 的纯函数是给未来程序化调用与回归测试用的。若嫌重复，可在 Task 1 基础上加 `cyberfield scenario verify --check-local-images` 子命令，但当前 YAGNI。

- [ ] **Step 2: 语法检查 + 可执行位**

Run: `chmod +x scripts/publish-scenario.sh && sh -n scripts/publish-scenario.sh && echo OK`
Expected: `OK`

- [ ] **Step 3: 加 Makefile 目标**

在 `Makefile` 的 `.PHONY` 行加 `publish`，并在 `verify-scenario` 之后插入：

```makefile
# 发布场景到比赛平台（本机零参数；远端传 API=/TOKEN=）
publish:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make publish SCENARIO=assets/scenarios/<名> [API=...] [TOKEN=...]' >&2; exit 1)
	sh ./scripts/publish-scenario.sh "$(SCENARIO)"
```

- [ ] **Step 4: 验证缺参数与目录不存在的报错**

Run:
```bash
make publish 2>&1 | head -2
make publish SCENARIO=assets/scenarios/does-not-exist 2>&1 | tail -1
```
Expected: 第一条打印用法；第二条打印 `publish-scenario: 场景目录不存在: ...`

- [ ] **Step 5: 验证防呆逻辑（不需要后端）**

Run: `API=http://10.0.0.1:9880 TOKEN=x make publish SCENARIO=assets/scenarios/test-mixed 2>&1 | tail -5`
Expected: 校验通过后，因 test-mixed 含 rootfs/qcow2 且目标非本机而报错，列出三种解法

Run: `API=http://10.0.0.1:9880 TOKEN=x make publish SCENARIO=assets/scenarios/campaign-L3-easy 2>&1 | tail -3`
Expected: 纯 OCI 放行，走到上传步骤才因连不上 10.0.0.1 失败（证明防呆没误伤）

- [ ] **Step 6: 提交**

```bash
git add scripts/publish-scenario.sh Makefile
git commit -m "feat: 新增 make publish 发布场景到比赛平台"
```

---

### Task 3: 把 publish-scenario.sh 纳入脚本契约

**Files:**
- Modify: `tests/contract/ingress_deployment_test.go:191`

- [ ] **Step 1: 扩展契约测试**

`TestComposeLifecycleDoesNotExecuteEnvironmentFile` 断言生命周期脚本不 `source` env 文件。把新脚本加入该列表——但它不含 `verify_project_ownership`/`flock`（不操作容器），所以只加到「不执行 env 文件」这一项，不加到 `TestOneCommandComposeLifecycleEntrypointsExist`。

将 `:191` 处的循环改为：

```go
	for _, name := range []string{"scripts/cyberfield-up.sh", "scripts/cyberfield-down.sh", "scripts/cyberfield-status.sh", "scripts/cyberfield-clean.sh", "scripts/publish-scenario.sh"} {
		script := readDeploymentFile(t, filepath.Join(root, name))
		require.NotContains(t, script, `. "$env_file"`, name)
		require.Contains(t, script, `*[!A-Z0-9_]*`, name)
	}
```

注意：原循环还断言 `export "$key=$value"`，但 `publish-scenario.sh` 直接赋值不 export，故该断言从循环中移出、单独对四个 compose 脚本断言：

```go
	for _, name := range []string{"scripts/cyberfield-up.sh", "scripts/cyberfield-down.sh", "scripts/cyberfield-status.sh", "scripts/cyberfield-clean.sh"} {
		require.Contains(t, readDeploymentFile(t, filepath.Join(root, name)), `export "$key=$value"`, name)
	}
```

- [ ] **Step 2: 跑契约测试**

Run: `go test ./tests/contract/ -count=1`
Expected: `ok`

- [ ] **Step 3: 提交**

```bash
git add tests/contract/ingress_deployment_test.go
git commit -m "test: 将 publish-scenario.sh 纳入脚本安全契约"
```

---

### Task 4: P1 端到端冒烟（需后端）

**Files:** 无（纯验证）

- [ ] **Step 1: 起后端**

Run: `make up`
Expected: 末尾 `cyberfield-up: all services are healthy`

- [ ] **Step 2: 发布**

Run: `make publish SCENARIO=assets/scenarios/campaign-L3-easy`
Expected: 打印 `publish-scenario: revision <id>` 与下一步提示

- [ ] **Step 3: 验证幂等**

Run: `make publish SCENARIO=assets/scenarios/campaign-L3-easy`
Expected: 打印**同一个** revision ID（digest 去重生效）

- [ ] **Step 4: 验证前端可见**

打开管理台 → 「场景」tab → 应看到 `campaign-L3-easy` 一行

---

# P2：列表补厚

### Task 5: 响应加 created_at 与节点数

**Files:**
- Modify: `internal/transport/httpapi/scenario.go:19-27`（结构）、`:110-112`（构造函数）
- Test: `internal/transport/httpapi/scenario_response_test.go`（新建）

- [ ] **Step 1: 写失败测试**

```go
package httpapi

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRevisionResponseExposesCreatedAt(t *testing.T) {
	created := time.Date(2026, 8, 31, 10, 0, 0, 0, time.UTC)
	revision := scenario.ScenarioRevision{ID: "r1", ScenarioID: "s1", Provider: "sysbox", Source: "topology.hcl", Digest: "d1", CreatedAt: created}
	response := revisionResponse(revision, true)
	require.Equal(t, "2026-08-31T10:00:00Z", response.CreatedAt)
}

func TestRevisionResponseOmitsZeroCreatedAt(t *testing.T) {
	revision := scenario.ScenarioRevision{ID: "r1", ScenarioID: "s1", Provider: "sysbox", Source: "topology.hcl", Digest: "d1"}
	require.Empty(t, revisionResponse(revision, true).CreatedAt)
}
```

在文件顶部 import 块加 `"github.com/pku-asal/cyberfield/internal/domain/scenario"`。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/transport/httpapi/ -run TestRevisionResponse -count=1`
Expected: FAIL，`response.CreatedAt undefined`

- [ ] **Step 3: 加字段**

`scenario.go:19-27` 结构体末尾加一行：

```go
	CreatedAt           string                     `json:"created_at,omitempty"`
```

`scenario.go:110-112` 构造函数改为：

```go
func revisionResponse(revision scenario.ScenarioRevision, competitionEligible bool) scenarioRevisionResponse {
	created := ""
	if !revision.CreatedAt.IsZero() {
		created = revision.CreatedAt.UTC().Format(time.RFC3339)
	}
	return scenarioRevisionResponse{ID: revision.ID, ScenarioID: revision.ScenarioID, Provider: revision.Provider, Source: revision.Source, Digest: revision.Digest, Bundle: revision.Bundle, CompetitionEligible: competitionEligible, CreatedAt: created}
}
```

确保 `scenario.go` import 了 `"time"`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/transport/httpapi/ -run TestRevisionResponse -count=1 -v`
Expected: 2 个用例 PASS

- [ ] **Step 5: 全量回归（响应形状变了，可能有快照测试）**

Run: `go test ./internal/transport/httpapi/ ./tests/contract/ -count=1`
Expected: `ok`。若有测试断言完整 JSON，按新增字段更新它们。

- [ ] **Step 6: 提交**

```bash
git add internal/transport/httpapi/scenario.go internal/transport/httpapi/scenario_response_test.go
git commit -m "feat: 场景 revision 响应暴露 created_at"
```

---

### Task 6: 前端场景表格展示发布时间

**Files:**
- Modify: `apps/web/src/api/admin.ts:11`（`ScenarioRevision` 类型）
- Modify: `apps/web/src/app/AdminConsole.tsx`（表格补列）

- [ ] **Step 1: 扩展类型**

`admin.ts:11` 已有 `created_at?: string`——确认无误则跳过；若无则加。当前定义：

```ts
export type ScenarioRevision = { id: string; scenario_id: string; provider: string; source: string; digest: string; created_at?: string };
```

- [ ] **Step 2: 表格加列**

`AdminConsole.tsx` 的 `ScenariosTab` 表头（现为「场景 ID / 最新 revision / provider」）加一列：

```tsx
              <TableHeader><TableRow>
                <TableHead>场景 ID</TableHead>
                <TableHead>最新 revision</TableHead>
                <TableHead>provider</TableHead>
                <TableHead>发布时间</TableHead>
              </TableRow></TableHeader>
```

对应行内加单元格（放在 `<TableCell>{s.provider}</TableCell>` 之后）：

```tsx
                    <TableCell className="text-muted-foreground text-xs">{formatPublishedAt(s.created_at)}</TableCell>
```

在 `AdminConsole.tsx` 文件末尾加辅助函数：

```tsx
function formatPublishedAt(value?: string) {
  if (!value) return "—";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return "—";
  return new Intl.DateTimeFormat("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(parsed);
}
```

- [ ] **Step 3: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出；vitest 全 PASS

- [ ] **Step 4: 提交**

```bash
git add apps/web/src/api/admin.ts apps/web/src/app/AdminConsole.tsx
git commit -m "feat: 管理台场景列表展示发布时间"
```

---

# P3：预览拓扑

### Task 7: 预览端点

**Files:**
- Modify: `internal/transport/httpapi/server.go:182`（注册路由）
- Modify: `internal/transport/httpapi/scenario.go`（handler）
- Test: `internal/transport/httpapi/scenario_preview_test.go`（新建）

- [ ] **Step 1: 注册路由**

`server.go:182` 的 `GET /v1/admin/scenarios` 之后加：

```go
	mux.HandleFunc("GET /v1/admin/scenario-revisions/{revision}/topology", s.adminOnly(s.getRevisionTopology))
```

- [ ] **Step 2: 写 handler**

加到 `scenario.go` 末尾。`s.topology` 已在 server 上可用（`room_projection.go:171` 已在用同一接口）。

```go
// getRevisionTopology exposes a published revision's topology metadata so the
// console can preview a scenario's shape before committing it to a Challenge.
func (s *server) getRevisionTopology(w http.ResponseWriter, r *http.Request) {
	if s.topology == nil {
		writeError(w, fmt.Errorf("topology metadata is not configured"))
		return
	}
	metadata, err := s.topology.GetRevisionTopologyMetadata(r.Context(), r.PathValue("revision"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, metadata)
}
```

- [ ] **Step 3: 写测试**

参照同目录既有 handler 测试的 server 构造方式（读 `server_test.go` 里现成的 fixture helper，复用它而非自造）。

```go
package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestGetRevisionTopologyReturnsMetadata(t *testing.T) {
	// 用与 server_test.go 中相同的 fixture 构造带 topology 的 server，
	// 令 GetRevisionTopologyMetadata 返回下面的 metadata。
	want := scenario.TopologyMetadata{
		Version: 1,
		Nodes:   []scenario.TopologyMetadataNode{{ID: "edge", Label: "Edge", Kind: "docker", Zone: "dmz"}},
	}
	srv := newTestServerWithTopology(t, want)

	request := httptest.NewRequest(http.MethodGet, "/v1/admin/scenario-revisions/rev-1/topology", nil)
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	recorder := httptest.NewRecorder()
	srv.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	var got scenario.TopologyMetadata
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
	require.Equal(t, want, got)
}

func TestGetRevisionTopologyRequiresAdmin(t *testing.T) {
	srv := newTestServerWithTopology(t, scenario.TopologyMetadata{})
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/scenario-revisions/rev-1/topology", nil)
	recorder := httptest.NewRecorder()
	srv.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
}
```

**实现前先读 `internal/transport/httpapi/server_test.go`**，找到既有的 server 构造 helper 与 admin token 常量，用它们替换上面的 `newTestServerWithTopology` / `testAdminToken`；若没有可直接复用的，就照既有测试的构造方式补一个最小 helper。

- [ ] **Step 4: 跑测试**

Run: `go test ./internal/transport/httpapi/ -run TestGetRevisionTopology -count=1 -v`
Expected: 2 个用例 PASS

- [ ] **Step 5: 更新 OpenAPI**

`docs/schemas/openapi.yaml` 加该端点。先 `grep -n "admin/scenarios" docs/schemas/openapi.yaml` 找到既有场景端点的写法，照抄结构补上 `/v1/admin/scenario-revisions/{revision}/topology`。

Run: `go run ./tools/validate-openapi` （若该工具需要参数，先看 `tools/validate-openapi/main.go` 的 usage）
Expected: 校验通过

- [ ] **Step 6: 提交**

```bash
git add internal/transport/httpapi/server.go internal/transport/httpapi/scenario.go internal/transport/httpapi/scenario_preview_test.go docs/schemas/openapi.yaml
git commit -m "feat: 新增场景 revision 拓扑预览端点"
```

---

### Task 8: 前端预览面板

**Files:**
- Modify: `apps/web/src/api/admin.ts`
- Modify: `apps/web/src/app/AdminConsole.tsx`
- Test: `apps/web/tests/admin.test.ts`

- [ ] **Step 1: 写失败测试**

照 `apps/web/tests/admin.test.ts` 既有用例的 fetch mock 写法追加：

```ts
it("fetches revision topology", async () => {
  const fetcher = vi.fn().mockResolvedValue(
    new Response(JSON.stringify({ version: 1, nodes: [{ id: "edge", label: "Edge", kind: "docker", zone: "dmz" }], links: [] }), { status: 200 }),
  );
  const session = { baseURL: "http://api.test", role: "admin", token: "t", assignmentID: "" } as const;
  const topology = await getRevisionTopology(session, "rev-1", fetcher);
  expect(topology.nodes).toHaveLength(1);
  expect(fetcher.mock.calls[0][0].toString()).toContain("/v1/admin/scenario-revisions/rev-1/topology");
});
```

在该文件 import 中加入 `getRevisionTopology`。若既有用例不传 `fetcher`，改为与它们一致的 mock 方式。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd apps/web && pnpm test -- admin`
Expected: FAIL，`getRevisionTopology is not exported`

- [ ] **Step 3: 加 API 函数**

`admin.ts` 末尾加：

```ts
export type TopologyNode = { id: string; label: string; kind: string; zone: string };
export type TopologyLink = { id: string; source: string; target: string };
export type RevisionTopology = { version: number; nodes: TopologyNode[]; links: TopologyLink[] };

export function getRevisionTopology(session: ConsoleSession, revisionID: string) {
  return createApiClient(session).get<RevisionTopology>(`/v1/admin/scenario-revisions/${encodeURIComponent(revisionID)}/topology`);
}
```

若测试按 Step 1 传了 `fetcher`，签名相应加第三个参数并透传给 `createApiClient({...session, fetcher})`——以 `admin.ts` 既有函数的实际写法为准，保持一致。

- [ ] **Step 4: 加预览面板**

`ScenariosTab` 内加状态与加载逻辑：

```tsx
  const [preview, setPreview] = useState<RevisionTopology>();
  const [previewError, setPreviewError] = useState<string>();

  const loadPreview = async (id: string) => {
    setPreview(undefined); setPreviewError(undefined);
    try { setPreview(await getRevisionTopology(session, id)); }
    catch (reason) { setPreviewError(reason instanceof Error ? reason.message : "预览加载失败"); }
  };
```

把表格行的 `onClick` 从 `() => onPublished(s.id)` 改为同时触发预览：

```tsx
                  <TableRow key={s.id} onClick={() => { onPublished(s.id); void loadPreview(s.id); }} className={`cursor-pointer ${s.id === revisionID ? "bg-muted/60" : ""}`}>
```

在「已发布场景」Card 之后插入预览 Card：

```tsx
      {(preview || previewError) && (
        <Card>
          <CardHeader><CardTitle className="text-base">拓扑预览</CardTitle></CardHeader>
          <CardContent>
            {previewError && <p className="text-destructive text-sm">{previewError}</p>}
            {preview && (
              <>
                <p className="text-muted-foreground text-sm mb-3">{preview.nodes.length} 节点 · {preview.links.length} 链路</p>
                <Table>
                  <TableHeader><TableRow>
                    <TableHead>节点</TableHead>
                    <TableHead>类型</TableHead>
                    <TableHead>区域</TableHead>
                  </TableRow></TableHeader>
                  <TableBody>
                    {preview.nodes.map((node) => (
                      <TableRow key={node.id}>
                        <TableCell className="font-medium">{node.label || node.id}</TableCell>
                        <TableCell className="font-mono text-xs">{node.kind}</TableCell>
                        <TableCell className="text-muted-foreground text-xs">{node.zone || "—"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </>
            )}
          </CardContent>
        </Card>
      )}
```

用表格而非 Phaser 图：Phaser 的 `TopologyScene` 需要 `RoomSnapshot` 形状（含 state/generation），与预览的 `TopologyMetadata` 不同；强行适配得造假状态。表格已满足「选题前看结构」的诉求，图形化留待确有需要时再做。

在 `ScenariosTab` 的 import 中加入 `getRevisionTopology` 与 `type RevisionTopology`。

- [ ] **Step 5: 跑测试 + typecheck**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: 全 PASS

- [ ] **Step 6: 提交**

```bash
git add apps/web/src/api/admin.ts apps/web/src/app/AdminConsole.tsx apps/web/tests/admin.test.ts
git commit -m "feat: 管理台场景拓扑预览"
```

---

# P4：试跑门禁

**核心洞察：** 沙箱状态机自带 `provisioning → initializing → verifying → ready`，初始化与验证由 river worker 自动驱动。所以试跑门禁**只需起沙箱后轮询状态**：落到 `ready` 即全部检查通过（含赛题自己的 `verification/services.yaml`），落到 `quarantined` 即失败。无需自己编排。

### Task 9: try-scenario.sh

**Files:**
- Create: `scripts/try-scenario.sh`
- Modify: `Makefile`

- [ ] **Step 1: 确认 prepare 与 sandbox 查询的 CLI 形态**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
go run ./cmd/cyberfield scenario prepare --help 2>&1 | head -20
go run ./cmd/cyberfield sandbox --help 2>&1 | head -20
```
Expected: 看清 `prepare` 的参数（`--instances`）与输出（sandbox_ids），以及 `sandbox` 子命令能否按 ID 查状态。**若 `sandbox` 子命令没有「查单个沙箱」的能力，改用 `curl` 打 `GET /v1/sandboxes/{id}`**（该端点已存在，见 `server.go:185`）。后续步骤按此处的实际结果调整命令。

- [ ] **Step 2: 写脚本**

```sh
#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'try-scenario: %s\n' "$*" >&2; exit 1; }

directory=${1:-}
[ -n "$directory" ] || fail '用法: try-scenario.sh <场景目录>'
[ -d "$directory" ] || fail "场景目录不存在: $directory"

api=${API:-${CYBERFIELD_API_URL:-}}
token=${TOKEN:-${CYBERFIELD_ADMIN_TOKEN:-}}
if [ -f "$env_file" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    [ "$key" != "$line" ] || continue
    case "$key" in CYBERFIELD_*) ;; *) continue ;; esac
    case "$key" in *[!A-Z0-9_]*) continue ;; esac
    value=${line#*=}
    [ "$key" = CYBERFIELD_API_URL ] && [ -z "$api" ] && api=$value
    [ "$key" = CYBERFIELD_HOME ] && cyberfield_home=$value
  done <"$env_file"
fi
api=${api:-http://127.0.0.1:9880}
if [ -z "$token" ]; then
  token_file=${cyberfield_home:-/var/lib/cyberfield}/secrets/admin-token
  [ -r "$token_file" ] || fail "取不到管理员 token。已尝试: \$TOKEN、\$CYBERFIELD_ADMIN_TOKEN、$token_file"
  token=$(cat "$token_file")
fi

# 1. 发布，拿 revision
printf 'try-scenario: 发布 %s\n' "$directory"
revision=$(sh "$script_dir/publish-scenario.sh" "$directory" | sed -n 's/^publish-scenario: revision //p')
[ -n "$revision" ] || fail '未能取得 revision ID'
printf 'try-scenario: revision %s\n' "$revision"

# 2. 起一套沙箱
printf 'try-scenario: 起沙箱…\n'
sandbox_id=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
  scenario prepare "$revision" --instances 1 | head -1)
[ -n "$sandbox_id" ] || fail '未能起沙箱'
printf 'try-scenario: sandbox %s\n' "$sandbox_id"

# 3. 轮询状态。初始化与验证由 river worker 自动驱动：
#    ready = 含赛题 verification 在内的全部检查通过；quarantined = 失败。
timeout=${TRY_TIMEOUT_SECONDS:-900}
elapsed=0
state=
while [ "$elapsed" -lt "$timeout" ]; do
  state=$(curl -fsS -H "Authorization: Bearer $token" "$api/v1/sandboxes/$sandbox_id" \
    | sed -n 's/.*"state"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
  case "$state" in
    ready|quarantined|destroy_failed) break ;;
  esac
  printf 'try-scenario: [%3ds] %s\n' "$elapsed" "${state:-未知}"
  sleep 10
  elapsed=$((elapsed + 10))
done

# 4. 报告 + 处置
if [ "$state" = ready ]; then
  printf 'try-scenario: ✅ 赛题可用（初始化与 verification 全部通过）\n'
  printf 'try-scenario: 拆除沙箱 %s\n' "$sandbox_id"
  curl -fsS -X POST -H "Authorization: Bearer $token" "$api/v1/sandboxes/$sandbox_id/destroy" >/dev/null \
    || printf 'try-scenario: 拆除失败，请手动清理 %s\n' "$sandbox_id" >&2
  exit 0
fi

printf 'try-scenario: ❌ 赛题未通过（最终状态: %s）\n' "${state:-超时}" >&2
printf 'try-scenario: 沙箱已保留供排查: %s\n' "$sandbox_id" >&2
printf '  查看状态: curl -H "Authorization: Bearer <token>" %s/v1/sandboxes/%s\n' "$api" "$sandbox_id" >&2
printf '  排查完拆除: curl -X POST -H "Authorization: Bearer <token>" %s/v1/sandboxes/%s/destroy\n' "$api" "$sandbox_id" >&2
exit 1
```

**关键设计：失败时保留沙箱**——verification 挂了必须能进去看为什么。

若 Step 1 发现 `prepare` 输出格式不是「每行一个 sandbox ID」，相应调整第 2 步的取值方式。

- [ ] **Step 3: 语法检查**

Run: `chmod +x scripts/try-scenario.sh && sh -n scripts/try-scenario.sh && echo OK`
Expected: `OK`

- [ ] **Step 4: 加 Makefile 目标**

`.PHONY` 加 `try-scenario`，并在 `publish` 之后插入：

```makefile
# 试跑门禁：起一套沙箱跑完初始化与赛题 verification，通过则拆除，失败则保留供排查
try-scenario:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make try-scenario SCENARIO=assets/scenarios/<名>' >&2; exit 1)
	sh ./scripts/try-scenario.sh "$(SCENARIO)"
```

- [ ] **Step 5: 纳入脚本契约**

在 Task 3 改过的循环里追加 `"scripts/try-scenario.sh"`，然后 `go test ./tests/contract/ -count=1`
Expected: `ok`

- [ ] **Step 6: 提交**

```bash
git add scripts/try-scenario.sh Makefile tests/contract/ingress_deployment_test.go
git commit -m "feat: 新增 make try-scenario 赛题试跑门禁"
```

---

### Task 10: P4 端到端验证（需后端）

**Files:** 无（纯验证）

- [ ] **Step 1: 确保后端在跑**

Run: `make status`
Expected: 服务健康。否则 `make up`

- [ ] **Step 2: 跑通过路径**

Run: `make try-scenario SCENARIO=assets/scenarios/campaign-L3-easy`
Expected: 依次打印 revision → sandbox → 若干轮状态 → `✅ 赛题可用` → 自动拆除，exit 0
（首次可能需数分钟拉镜像；`TRY_TIMEOUT_SECONDS` 可调）

- [ ] **Step 3: 验证失败路径保留沙箱**

制造一个必失败的 verification：

```bash
cp assets/scenarios/campaign-L3-easy/verification/services.yaml /tmp/services.yaml.bak
python3 - <<'EOF'
import pathlib
p = pathlib.Path("assets/scenarios/campaign-L3-easy/verification/services.yaml")
text = p.read_text()
p.write_text(text.replace("http://127.0.0.1:8080/", "http://127.0.0.1:9999/", 1))
EOF
make try-scenario SCENARIO=assets/scenarios/campaign-L3-easy; echo "exit=$?"
cp /tmp/services.yaml.bak assets/scenarios/campaign-L3-easy/verification/services.yaml
```
Expected: `❌ 赛题未通过`，打印保留的 sandbox ID 与两条排查命令，exit=1

- [ ] **Step 4: 清理遗留沙箱**

Run: 用 Step 3 输出的 destroy 命令拆掉保留的沙箱，然后 `make status` 确认无遗留

- [ ] **Step 5: 全量回归**

Run: `make test-unit && cd apps/web && npx tsc -b && pnpm test`
Expected: 全 PASS

---

## 自查结果

**Spec 覆盖：** 已定稿 spec 的五步流程 → Task 2；本地镜像防呆 → Task 1+2；契约测试 → Task 3；端到端冒烟 → Task 4。spec 中「不做 publish-all / 不做镜像分发 / 不做后端自动扫描」三项 YAGNI 在计划中均未出现，符合。

**已修正的不一致：**
- Task 2 的防呆用 `grep` 而 Task 1 是 Go 纯函数——已在 Task 2 中说明理由并给出未来合并路径，避免实现者困惑于"为何有两套判定"。
- Task 3 原本会把 `export "$key=$value"` 断言套到 `publish-scenario.sh` 上（该脚本不 export），已拆成两个循环。
- Task 8 放弃 Phaser 图改用表格——已说明原因（`TopologyMetadata` 与 `RoomSnapshot` 形状不同，适配需造假状态）。

**遗留的实现期不确定性**（已在对应步骤标注为「先确认再写」，非占位符）：
- Task 7 Step 3：测试 server 的构造 helper 名称需从 `server_test.go` 实读。
- Task 9 Step 1：`scenario prepare` 的输出格式需实跑确认。

这两处都给了明确的确认命令与回退方案。
