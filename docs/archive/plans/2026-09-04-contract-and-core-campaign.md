# 契约先行 + core/campaign 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 `api/sysbox.v1.yaml`（CyberField 对 sysbox 的契约需求，同时是 sysbox 侧的实现依据），以及 `internal/core/campaign` 这个零 IO 的收敛内核——包含 `Decide` 纯函数及其穷举动作表测试。

**Architecture:** 新代码以**增量方式**与旧代码并存：`internal/core/` 与既有 `internal/domain/`、`internal/infra/` 无目录冲突，因此全程 `go build ./...` 与 `make test` 保持绿色，不存在「中间不可用」窗口。旧代码的删除属于后续计划（P3/P4），本计划一行不删。`core` 层唯一的硬约束是**只 import 标准库**，由架构测试强制。

**Tech Stack:** Go 1.26.1 · `github.com/stretchr/testify/require`（既有约定）· `gopkg.in/yaml.v3`（契约解析，仓库已在 `tools/validate-openapi` 中使用）· OpenAPI 3.0.3

**依据：** `docs/architecture.md` 第二、三、五、七节

**不在本计划范围：** `internal/core/scenario`、`internal/core/canary`（下一份计划）；`app/`、`adapter/`、`store`、迁移、HTTP（P3）；接入真实 sysbox（P4）

---

## 文件结构

| 文件 | 职责 |
|---|---|
| `api/sysbox.v1.yaml` | 我们向 sysbox 要求的契约。只描述**我们消费的**端点与 schema，不描述 sysbox 的全部能力 |
| `tests/contract/sysbox_contract_test.go` | 断言契约文件包含架构文档第七节列出的每一项，防止契约被悄悄削减 |
| `internal/core/campaign/status.go` | `TopologyStatus` / `Condition` / `Phase`——core 自有的观测值类型（**不是**从 OpenAPI 生成的 wire 类型） |
| `internal/core/campaign/assignment.go` | `Assignment` 模型 + 确定性 topology 名派生 |
| `internal/core/campaign/campaign.go` | `Campaign` 五态状态机 |
| `internal/core/campaign/action.go` | `Action` / `ActionKind` / `DecisionInput` |
| `internal/core/campaign/decide.go` | `Decide` 纯函数——本计划的核心 |
| `internal/core/campaign/invariant.go` | 孤儿检测、deadline 分层校验 |
| `tests/architecture/boundaries_test.go` | 修改：解禁目录名 + 新增 core 纯度测试 |
| `docs/architecture.md` | 修改：修正两处与实现不一致的表述 |

**为什么 `TopologyStatus` 定义在 core 而不是从 `api/sysbox.v1.yaml` 生成**：core 只能 import 标准库，而生成的 wire 类型带 JSON tag 与外部依赖。`adapter/sysbox`（P3）负责 wire → core 的映射。契约变了只影响 adapter，core 不动。

---

## Task 0：解除历史禁令并修正文档

`tests/architecture/boundaries_test.go:20` 的 `forbiddenLegacyDirectories` 把 `internal/core` 与 `internal/adapter` 列为必须不存在——那是上一轮重构留下的黑名单，正好挡住新架构的两个目录名。必须先解禁，否则 Task 2 一建目录测试就红。

同时修正 `docs/architecture.md` 中两处与本计划实现不一致的表述（写文档时未核对仓库现状）。

**Files:**
- Modify: `tests/architecture/boundaries_test.go:20-36`
- Modify: `docs/architecture.md`

- [ ] **Step 1：确认禁令当前是生效的**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && mkdir -p internal/core/campaign && go test ./tests/architecture/ -run TestLegacyDirectoriesAreAbsent -v; rmdir internal/core/campaign internal/core
```

Expected: FAIL，输出包含 `internal/core must be removed`。这证明禁令确实会挡路。

- [ ] **Step 2：从黑名单移除两个目录名**

在 `tests/architecture/boundaries_test.go` 中删除 `forbiddenLegacyDirectories` 里的这两行：

```go
	"internal/core",
```
```go
	"internal/adapter",
```

保留 `"internal/adapters"`（复数）——新架构用单数 `adapter`，复数仍应禁止，避免两种写法并存。

修改后该切片应为：

```go
var forbiddenLegacyDirectories = []string{
	"internal/workflow",
	"internal/api",
	"internal/connection",
	"internal/profile",
	"internal/ingress",
	"internal/catalog",
	"internal/sandbox",
	"internal/initialization",
	"internal/access",
	"internal/competition",
	"internal/observation",
	"internal/scenarioverify",
	"internal/adapters",
}
```

- [ ] **Step 3：验证禁令已解除且其余禁令仍在**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./tests/architecture/ -run TestLegacyDirectoriesAreAbsent -v
```

Expected: PASS

- [ ] **Step 4：修正 architecture.md 的两处不一致**

第五节仓库结构里 `├── test/           集成、e2e、故障注入、架构约束` 改为：

```
├── tests/          集成、e2e、故障注入、架构约束、契约
```

理由：仓库既有约定是 `tests/`（复数），已有 `tests/architecture/`、`tests/integration/` 等六个子目录。改名是纯粹的 churn。

第三节的 `func Decide(expected Assignment, observed *TopologyStatus, now time.Time) Action` 改为：

```go
// 无 IO。这是新仓库最重要的可测点。
func Decide(in DecisionInput) Action
```

并在其下补一句：

```
`DecisionInput` 聚合 assignment、观测状态、campaign 状态、重建预算与当前时间——
用结构体而非位置参数，是因为动作表需要 campaign 状态（archive 触发销毁）与
重建预算，且这两项将来还会增加，位置参数会不断改签名。
```

- [ ] **Step 5：全量测试与提交**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go build ./... && go test ./tests/architecture/
```

Expected: 编译通过，架构测试全部 PASS

```bash
git add tests/architecture/boundaries_test.go docs/architecture.md
git commit -m "chore: 解除 internal/core 与 internal/adapter 的历史禁令

上一轮重构的黑名单挡住了新架构的两个目录名。保留 internal/adapters
（复数）的禁令，避免单复数两种写法并存。同时修正 architecture.md 中
tests/ 目录名与 Decide 签名两处与仓库现状不符的表述。"
```

---

## Task 1：`api/sysbox.v1.yaml` 契约

这份文件是两仓库唯一的协同面：CyberField 按它编程，sysbox 按它实现。它只描述**我们消费的**端点，不描述 sysbox 的全部能力。

测试先行的形式是「契约完备性测试」——断言文件包含架构文档第七节列出的每一项。没有它，契约会在后续迭代中被悄悄削减而无人察觉。

**Files:**
- Create: `api/sysbox.v1.yaml`
- Create: `tests/contract/sysbox_contract_test.go`

- [ ] **Step 1：写失败的契约测试**

Create `tests/contract/sysbox_contract_test.go`:

```go
package contract_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// requiredOperations mirrors docs/architecture.md section 7. Removing a row here
// without removing the corresponding consumer is how a contract silently shrinks.
var requiredOperations = []struct{ path, method string }{
	{"/v1/topologies", "get"},
	{"/v1/topologies/{topology}", "get"},
	{"/v1/topologies/{topology}/apply", "post"},
	{"/v1/topologies/{topology}/destroy", "post"},
	{"/v1/topologies/{topology}/reset", "post"},
}

func TestSysboxContractDeclaresEveryConsumedOperation(t *testing.T) {
	document := loadContract(t)
	paths, ok := document["paths"].(map[string]any)
	require.True(t, ok, "contract must declare paths")

	for _, operation := range requiredOperations {
		item, found := paths[operation.path].(map[string]any)
		require.Truef(t, found, "contract is missing path %s", operation.path)
		_, found = item[operation.method]
		require.Truef(t, found, "contract is missing %s %s", operation.method, operation.path)
	}
}

func TestSysboxContractDeclaresThreeValuedConditionStatus(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "ConditionStatus")
	values, ok := schema["enum"].([]any)
	require.True(t, ok, "ConditionStatus must be an enum")

	present := map[string]bool{}
	for _, value := range values {
		text, isText := value.(string)
		require.True(t, isText, "enum values must be strings")
		present[text] = true
	}
	// Unknown must be distinguishable from False: "not evaluated yet" and
	// "evaluated and failed" drive different reconciler actions.
	require.Equal(t, map[string]bool{"True": true, "False": true, "Unknown": true}, present)
}

func TestSysboxContractDeclaresTopologyStatusFields(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "TopologyStatus")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "TopologyStatus must declare properties")

	for _, field := range []string{"phase", "deadline_at", "conditions", "observed_revision"} {
		_, found := properties[field]
		require.Truef(t, found, "TopologyStatus is missing field %s", field)
	}
}

func TestSysboxContractDeclaresSensitiveApplyInputs(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "ApplyRequest")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ApplyRequest must declare properties")
	_, found := properties["inputs"]
	require.True(t, found, "ApplyRequest must carry sensitive inputs; canary injection depends on it")
}

func contractSchema(t *testing.T, document map[string]any, name string) map[string]any {
	t.Helper()
	components, ok := document["components"].(map[string]any)
	require.True(t, ok, "contract must declare components")
	schemas, ok := components["schemas"].(map[string]any)
	require.True(t, ok, "contract must declare component schemas")
	schema, ok := schemas[name].(map[string]any)
	require.Truef(t, ok, "contract is missing schema %s", name)
	return schema
}

func loadContract(t *testing.T) map[string]any {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))

	raw, err := os.ReadFile(filepath.Join(root, "api", "sysbox.v1.yaml"))
	require.NoError(t, err, "api/sysbox.v1.yaml must exist")

	document := map[string]any{}
	require.NoError(t, yaml.Unmarshal(raw, &document))
	return document
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./tests/contract/ -v
```

Expected: 四个测试全部 FAIL，错误为 `api/sysbox.v1.yaml must exist`（`open ...: no such file or directory`）

- [ ] **Step 3：写契约文件**

Create `api/sysbox.v1.yaml`:

```yaml
openapi: 3.0.3
info:
  title: Sysbox API — CyberField consumer contract
  version: "1.0.0"
  description: |
    CyberField 对 sysbox 的契约需求。本文件只描述 CyberField 消费的端点，
    不描述 sysbox 的全部能力；sysbox 可以有更多端点，但不得改变这里声明的语义。

    对应 docs/architecture.md 第七节。标注 x-cyberfield-status: pending 的
    端点或字段是 sysbox 侧尚未实现的部分。

servers:
  - url: http://127.0.0.1:8080

paths:
  /v1/topologies:
    get:
      operationId: listTopologies
      summary: 列出 topology，供孤儿检测使用
      parameters:
        - name: prefix
          in: query
          required: false
          schema:
            type: string
          description: 按名字前缀过滤。CyberField 用 "cf-" 找出自己管理的 topology。
      responses:
        "200":
          description: topology 名列表
          content:
            application/json:
              schema:
                type: object
                required: [topologies]
                properties:
                  topologies:
                    type: array
                    items:
                      type: string

  /v1/topologies/{topology}:
    get:
      operationId: getTopology
      summary: 读取一个 topology 的收敛状态
      x-cyberfield-status: pending
      parameters:
        - $ref: "#/components/parameters/TopologyName"
      responses:
        "200":
          description: 当前状态
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Topology"
        "404":
          description: topology 不存在。CyberField 据此决定创建。

  /v1/topologies/{topology}/apply:
    post:
      operationId: applyTopology
      summary: 以指定 revision 与 sensitive 输入收敛该 topology
      x-cyberfield-status: pending
      parameters:
        - $ref: "#/components/parameters/TopologyName"
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ApplyRequest"
      responses:
        "202":
          description: 已受理，收敛异步进行
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Topology"

  /v1/topologies/{topology}/destroy:
    post:
      operationId: destroyTopology
      summary: 按逆序销毁该 topology 的全部资源
      parameters:
        - $ref: "#/components/parameters/TopologyName"
      responses:
        "202":
          description: 已受理

  /v1/topologies/{topology}/reset:
    post:
      operationId: resetTopology
      summary: 从不可变基线恢复 guest，保留网络身份
      parameters:
        - $ref: "#/components/parameters/TopologyName"
      responses:
        "202":
          description: 已受理

components:
  parameters:
    TopologyName:
      name: topology
      in: path
      required: true
      schema:
        type: string

  schemas:
    ConditionStatus:
      type: string
      description: |
        Kubernetes 约定的三值。Unknown 表示尚未评估，与 False（已评估且失败）
        语义不同——这个区分是必须的，否则「还没检查」和「检查失败」在消费者侧
        无法区分，收敛器会把前者误判为终态失败。
      enum: [ "True", "False", "Unknown" ]

    ConditionType:
      type: string
      description: |
        Ready = Applied ∧ Provisioned ∧ Asserted，由 sysbox 计算并报告。
        sysbox 只报告不强制：断言失败时照常交付 topology，门禁是消费者策略。
      enum: [ Applied, Provisioned, Asserted, Ready ]

    Condition:
      type: object
      required: [type, status]
      properties:
        type:
          $ref: "#/components/schemas/ConditionType"
        status:
          $ref: "#/components/schemas/ConditionStatus"
        observed_at:
          type: string
          format: date-time
        reason:
          type: string
          description: 简短枚举，例如 CheckFailed
        message:
          type: string
          description: |
            人类可读原因。Asserted=False 时，此处是赛题作者在 assert 块里写的
            error_message 原文——CyberField 原样存进 assignment_events。
        failed_checks:
          type: array
          items:
            type: string

    Phase:
      type: string
      enum: [ converging, ready, failed, destroying, gone ]

    TopologyStatus:
      type: object
      required: [phase, conditions]
      properties:
        observed_revision:
          type: string
          description: 当前已收敛到的 revision digest
        phase:
          $ref: "#/components/schemas/Phase"
        deadline_at:
          type: string
          format: date-time
          description: |
            sysbox 自身拒绝无限收敛的时刻。它属于 sysbox 而不只属于消费者：
            这样每个消费者都免费获得有界行为。
        conditions:
          type: array
          items:
            $ref: "#/components/schemas/Condition"
        nodes:
          type: array
          items:
            $ref: "#/components/schemas/Node"
        outputs:
          type: object
          additionalProperties: true
          description: gateway 据此开通访问

    Node:
      type: object
      properties:
        name:
          type: string
        address:
          type: string
        state:
          type: string

    Topology:
      type: object
      required: [name, status]
      properties:
        name:
          type: string
        status:
          $ref: "#/components/schemas/TopologyStatus"

    ApplyRequest:
      type: object
      required: [revision]
      properties:
        revision:
          type: string
          description: 要收敛到的 revision digest
        inputs:
          type: object
          additionalProperties:
            type: string
          description: |
            sensitive 变量的值（canary 等）。明文仅存在于本请求体与 run 期间：
            不得进入 sysbox 的 state backend、topology outputs、run 日志或审计记录。
            该约束在 sysbox 侧必须有自动化泄漏测试，不得仅以注释表达。
          x-cyberfield-sensitive: true
        deadline_at:
          type: string
          format: date-time
          description: 本次收敛的截止时刻；到点即落终态失败，不再等待
```

- [ ] **Step 4：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go mod tidy && go test ./tests/contract/ -v
```

Expected: 四个测试全部 PASS。`go mod tidy` 会把 `gopkg.in/yaml.v3` 从 indirect 提为直接依赖（`tools/validate-openapi` 早已直接 import 它，go.mod 是陈的）。

- [ ] **Step 5：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add api/sysbox.v1.yaml tests/contract/sysbox_contract_test.go go.mod go.sum
git commit -m "feat(api): 落地 CyberField 对 sysbox 的消费者契约

api/sysbox.v1.yaml 是两仓库唯一的协同面：CyberField 按它编程，sysbox
按它实现。只描述我们消费的端点，pending 标注 sysbox 侧未实现的部分。

契约完备性测试断言 architecture.md 第七节的每一项都在文件里，特别是
ConditionStatus 的三值——Unknown 与 False 混同会让收敛器把「还没检查」
误判为终态失败。"
```

---

## Task 2：`TopologyStatus` 值类型

core 自有的观测值类型。**不是**从 OpenAPI 生成的 wire 类型——core 只能 import 标准库，而生成类型带 JSON tag 与外部依赖。`adapter/sysbox`（P3）负责 wire → core 的映射。

**Files:**
- Create: `internal/core/campaign/status.go`
- Create: `internal/core/campaign/status_test.go`
- Modify: `tests/architecture/boundaries_test.go`

> **为什么纯度测试在这里而不在 Task 7**（2026-09-04 代码审查后调整）：Task 0 解禁了
> `internal/core`，而原计划把 `TestCoreImportsOnlyTheStandardLibrary` 放在 Task 7。
> 那样 Tasks 2–6 会把真实代码填进 `internal/core` 并各自提交，中间存在**多个提交的
> 无人看守窗口**，只靠作者自觉。闸门必须与它守护的第一个文件同批落地。

- [ ] **Step 1：写失败的测试**

Create `internal/core/campaign/status_test.go`:

```go
package campaign_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestConditionReportsWhetherTheTopologyEvaluatedIt(t *testing.T) {
	status := campaign.TopologyStatus{
		Conditions: []campaign.Condition{
			{Type: campaign.ConditionApplied, Status: campaign.ConditionTrue},
		},
	}

	applied, found := status.Condition(campaign.ConditionApplied)
	require.True(t, found)
	require.Equal(t, campaign.ConditionTrue, applied.Status)

	// A condition the topology never reported is not the same as one it
	// reported as Unknown; the caller must be able to tell them apart.
	_, found = status.Condition(campaign.ConditionAsserted)
	require.False(t, found)
}

func TestIsReadyRequiresAnExplicitTrue(t *testing.T) {
	for name, testCase := range map[string]struct {
		conditions []campaign.Condition
		expected   bool
	}{
		"ready true": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}},
			expected:   true,
		},
		"ready false": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionFalse}},
			expected:   false,
		},
		"ready unknown": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionUnknown}},
			expected:   false,
		},
		"ready absent": {
			conditions: nil,
			expected:   false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status := campaign.TopologyStatus{Conditions: testCase.conditions}
			require.Equal(t, testCase.expected, status.IsReady())
		})
	}
}

func TestAssertionFailedOnlyOnExplicitFalse(t *testing.T) {
	for name, testCase := range map[string]struct {
		conditions []campaign.Condition
		expected   bool
	}{
		"asserted false": {
			conditions: []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse}},
			expected:   true,
		},
		// Unknown means the checks have not run yet. Treating it as a failure
		// would fail every assignment during the converging window.
		"asserted unknown": {
			conditions: []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionUnknown}},
			expected:   false,
		},
		"asserted absent": {
			conditions: nil,
			expected:   false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status := campaign.TopologyStatus{Conditions: testCase.conditions}
			require.Equal(t, testCase.expected, status.AssertionFailed())
		})
	}
}

func TestAssertionMessageCarriesTheScenarioAuthorText(t *testing.T) {
	status := campaign.TopologyStatus{
		Conditions: []campaign.Condition{{
			Type:    campaign.ConditionAsserted,
			Status:  campaign.ConditionFalse,
			Reason:  "CheckFailed",
			Message: "edge 不应能连到 core:5432，但连上了",
		}},
	}
	require.Equal(t, "edge 不应能连到 core:5432，但连上了", status.AssertionMessage())
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 编译失败，`no required module provides package .../internal/core/campaign`

- [ ] **Step 3：写实现**

Create `internal/core/campaign/status.go`:

```go
// Package campaign holds the convergence kernel: the expected state of one
// competition, the observed state of its topologies, and the pure function that
// decides what to do about the difference. It imports the standard library only.
package campaign

import "time"

// ConditionStatus follows the Kubernetes convention. Unknown means "not
// evaluated yet" and is deliberately distinct from False, which means
// "evaluated and failed".
type ConditionStatus string

const (
	ConditionTrue    ConditionStatus = "True"
	ConditionFalse   ConditionStatus = "False"
	ConditionUnknown ConditionStatus = "Unknown"
)

type ConditionType string

const (
	ConditionApplied     ConditionType = "Applied"
	ConditionProvisioned ConditionType = "Provisioned"
	ConditionAsserted    ConditionType = "Asserted"
	ConditionReady       ConditionType = "Ready"
)

type Condition struct {
	Type         ConditionType
	Status       ConditionStatus
	ObservedAt   time.Time
	Reason       string
	Message      string
	FailedChecks []string
}

type Phase string

const (
	PhaseConverging Phase = "converging"
	PhaseReady      Phase = "ready"
	PhaseFailed     Phase = "failed"
	PhaseDestroying Phase = "destroying"
	PhaseGone       Phase = "gone"
)

// TopologyStatus is the observed half of the reconciler's input. Sysbox owns
// every field here; CyberField never writes one.
type TopologyStatus struct {
	Name             string
	ObservedRevision string
	Phase            Phase
	DeadlineAt       time.Time
	Conditions       []Condition
}

// Condition returns the named condition. found is false when the topology never
// reported it at all, which the caller must not confuse with a reported Unknown.
func (s TopologyStatus) Condition(conditionType ConditionType) (Condition, bool) {
	for _, candidate := range s.Conditions {
		if candidate.Type == conditionType {
			return candidate, true
		}
	}
	return Condition{}, false
}

func (s TopologyStatus) IsReady() bool {
	condition, found := s.Condition(ConditionReady)
	return found && condition.Status == ConditionTrue
}

// AssertionFailed reports an evaluated failure only. Unknown means the checks
// have not run yet; treating it as failure would fail every assignment during
// the converging window.
func (s TopologyStatus) AssertionFailed() bool {
	condition, found := s.Condition(ConditionAsserted)
	return found && condition.Status == ConditionFalse
}

// AssertionMessage returns the scenario author's own error_message text, which
// is the most diagnosable string available when a check fails.
func (s TopologyStatus) AssertionMessage() string {
	condition, _ := s.Condition(ConditionAsserted)
	return condition.Message
}
```

- [ ] **Step 4：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 全部 PASS

- [ ] **Step 5：立刻加上纯度闸门**

`internal/core` 现在有了第一个文件，闸门必须同批落地。在 `tests/architecture/boundaries_test.go` 中，`TestIngressAgentDoesNotImportCompetition` 之后插入：

```go
func TestCoreImportsOnlyTheStandardLibrary(t *testing.T) {
	root := repositoryRoot(t)
	// packageImports returns an empty map for a missing directory, so deleting
	// internal/core would make this test vacuously pass without this check.
	_, err := os.Stat(filepath.Join(root, "internal", "core", "campaign"))
	require.NoError(t, err, "internal/core/campaign must exist")

	packages := packageImports(t, filepath.Join("internal", "core"))
	require.NotEmpty(t, packages, "internal/core must contain Go files with imports")

	for path, imports := range packages {
		for _, imported := range imports {
			// Standard library import paths never contain a dot in their first
			// segment; every module path does.
			first := strings.Split(imported, "/")[0]
			require.NotContainsf(t, first, ".",
				"%s imports %s; internal/core may import the standard library only", path, imported)
		}
	}
}
```

同时给 `forbiddenLegacyDirectories` 加一行注释——Task 0 之后这个切片混了两类条目，读者无从分辨：

```go
// forbiddenLegacyDirectories holds two kinds of entry: the flat directory names
// the domain refactor replaced, and internal/adapters — a second spelling of the
// new architecture's internal/adapter, banned before the two can coexist.
var forbiddenLegacyDirectories = []string{
```

- [ ] **Step 6：证明闸门真的会红**

临时在 `internal/core/campaign/status.go` 的 import 块加入 `"github.com/stretchr/testify/require"`，并在文件末尾加 `var _ = require.New`，然后运行：

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./tests/architecture/ -run TestCoreImportsOnlyTheStandardLibrary -v
```

Expected: FAIL，输出包含 `internal/core/campaign/status.go imports github.com/stretchr/testify/require`

随后**撤销这两处临时改动**，重新运行确认恢复 PASS：

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./tests/architecture/ -run TestCoreImportsOnlyTheStandardLibrary -v
```

Expected: PASS

一个从未失败过的测试不能算闸门。这一步不可跳过。

- [ ] **Step 7：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add internal/core/campaign/status.go internal/core/campaign/status_test.go tests/architecture/boundaries_test.go
git commit -m "feat(core): TopologyStatus 值类型，并同批落地纯度闸门

core 自有的观测值类型，非 OpenAPI 生成的 wire 类型——core 只 import
标准库，adapter 负责 wire→core 映射，契约变了不波及 core。

Unknown 与 False 严格区分：AssertionFailed 只在显式 False 时为真，
否则收敛器会在 check 尚未跑完的收敛窗口里把每个 assignment 判失败。

TestCoreImportsOnlyTheStandardLibrary 与第一个 core 文件同批落地：闸门
晚于它守护的代码，中间就是无人看守的窗口。测试单独断言目录存在——
packageImports 对缺失目录返回空 map，否则删掉 internal/core 反而会让
测试通过。"
```

---

## Task 3：`Assignment` 与确定性 topology 名

topology 名是 assignment 与 sysbox 资源之间**唯一**的映射，不存在第二张映射表。这让孤儿资源可以用「列 sysbox 的 `cf-` 前缀 topology，减去期望表」查出。

**Files:**
- Create: `internal/core/campaign/assignment.go`
- Create: `internal/core/campaign/assignment_test.go`

- [ ] **Step 1：写失败的测试**

Create `internal/core/campaign/assignment_test.go`:

```go
package campaign_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestDeriveTopologyNameIsDeterministic(t *testing.T) {
	first, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)
	second, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.True(t, strings.HasPrefix(first, campaign.TopologyNamePrefix),
		"managed topologies must carry the prefix so orphan detection can find them")
}

func TestDeriveTopologyNameSeparatesTeamsScenariosAndGenerations(t *testing.T) {
	base, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)

	otherTeam, err := campaign.DeriveTopologyName("spring25", "team-b", "sha256:abc123", 0)
	require.NoError(t, err)
	require.NotEqual(t, base, otherTeam)

	otherScenario, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:def456", 0)
	require.NoError(t, err)
	require.NotEqual(t, base, otherScenario)

	// A rebuild must not reuse the name: the previous generation may still be
	// destroying, and it may need to be kept for forensics.
	nextGeneration, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 1)
	require.NoError(t, err)
	require.NotEqual(t, base, nextGeneration)
}

func TestDeriveTopologyNameRejectsUnusableIdentifiers(t *testing.T) {
	for name, testCase := range map[string]struct {
		campaignID, teamID, revisionID string
		generation                     int
	}{
		"empty campaign":     {"", "team-a", "sha256:abc", 0},
		"empty team":         {"spring25", "", "sha256:abc", 0},
		"empty revision":     {"spring25", "team-a", "", 0},
		"uppercase team":     {"spring25", "Team-A", "sha256:abc", 0},
		"underscore team":    {"spring25", "team_a", "sha256:abc", 0},
		"leading dash team":  {"spring25", "-team", "sha256:abc", 0},
		"negative generation": {"spring25", "team-a", "sha256:abc", -1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := campaign.DeriveTopologyName(testCase.campaignID, testCase.teamID, testCase.revisionID, testCase.generation)
			require.ErrorIs(t, err, campaign.ErrInvalidAssignment)
		})
	}
}

func TestAssignmentIsTerminalOnlyWithAnOutcome(t *testing.T) {
	pending := campaign.Assignment{}
	require.False(t, pending.IsTerminal())

	ready := campaign.OutcomeReady
	settled := campaign.Assignment{Outcome: &ready}
	require.True(t, settled.IsTerminal())
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -run TestDeriveTopologyName -v
```

Expected: 编译失败，`undefined: campaign.DeriveTopologyName`

- [ ] **Step 3：写实现**

Create `internal/core/campaign/assignment.go`:

```go
package campaign

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var ErrInvalidAssignment = errors.New("invalid assignment")

// TopologyNamePrefix marks every topology this control plane manages. Orphan
// detection lists topologies carrying it and subtracts the expected set.
const TopologyNamePrefix = "cf-"

// identifierPattern keeps derived names inside what DNS-like resource names
// accept: lowercase, digits and dashes, never leading with a dash.
var identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type Outcome string

const (
	OutcomeReady     Outcome = "ready"
	OutcomeFailed    Outcome = "failed"
	OutcomeDestroyed Outcome = "destroyed"
)

type FailureClass string

const (
	FailureTimeout          FailureClass = "timeout"
	FailureAssertionFailed  FailureClass = "assertion_failed"
	FailureRebuildExhausted FailureClass = "rebuild_exhausted"
)

// Assignment is the only entity in the system with a lifecycle. It carries the
// expected state, written once at commit, and the terminal outcome, written
// once by the reconciler. It deliberately has no intermediate state field: the
// current phase is projected from the topology's conditions on every read.
type Assignment struct {
	ID                 string
	CampaignID         string
	TeamID             string
	ScenarioRevisionID string
	TopologyName       string
	InputsDigest       string
	ReadyDeadlineAt    time.Time

	Outcome        *Outcome
	FailureClass   FailureClass
	FailureMessage string
	Generation     int
}

func (a Assignment) IsTerminal() bool { return a.Outcome != nil }

// DeriveTopologyName builds the deterministic sysbox topology name for one
// generation of one assignment. This name is the only mapping between an
// assignment and its topology; no table records it.
func DeriveTopologyName(campaignID, teamID, scenarioRevisionID string, generation int) (string, error) {
	if !identifierPattern.MatchString(campaignID) {
		return "", fmt.Errorf("%w: campaign id %q", ErrInvalidAssignment, campaignID)
	}
	if !identifierPattern.MatchString(teamID) {
		return "", fmt.Errorf("%w: team id %q", ErrInvalidAssignment, teamID)
	}
	if scenarioRevisionID == "" {
		return "", fmt.Errorf("%w: empty scenario revision", ErrInvalidAssignment)
	}
	if generation < 0 {
		return "", fmt.Errorf("%w: negative generation %d", ErrInvalidAssignment, generation)
	}

	// The revision id is a digest with a prefix and is far too long for a
	// resource name, so it is hashed down. Collisions across two revisions of
	// the same scenario would need a 32-bit match and would only affect naming
	// within one campaign.
	sum := sha256.Sum256([]byte(scenarioRevisionID))
	short := hex.EncodeToString(sum[:])[:8]

	return fmt.Sprintf("%s%s-%s-%s-g%d", TopologyNamePrefix, campaignID, teamID, short, generation), nil
}
```

- [ ] **Step 4：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 全部 PASS

- [ ] **Step 5：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add internal/core/campaign/assignment.go internal/core/campaign/assignment_test.go
git commit -m "feat(core): Assignment 模型与确定性 topology 名派生

名字即映射，不存映射表：孤儿资源由「列 cf- 前缀 topology 减去期望表」
查出。generation 进名字，重建不复用——上一代可能仍在销毁，也可能要留作
取证证据。

Assignment 没有中间状态字段，只有期望与终态；phase 每次读时从 conditions
投影。"
```

---

## Task 4：`Campaign` 五态状态机

没有 `preparing` / `ready` 两个态——「是否全部就绪」是对 assignments 的投影查询，不是 campaign 上的可写字段。旧系统正是在这里长出了第一层影子。

**Files:**
- Create: `internal/core/campaign/campaign.go`
- Create: `internal/core/campaign/campaign_test.go`

- [ ] **Step 1：写失败的测试**

Create `internal/core/campaign/campaign_test.go`:

```go
package campaign_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestCampaignAllowsOnlyTheDeclaredTransitions(t *testing.T) {
	for name, testCase := range map[string]struct {
		from, to campaign.State
		allowed  bool
	}{
		"draft to committed":     {campaign.StateDraft, campaign.StateCommitted, true},
		"committed to open":      {campaign.StateCommitted, campaign.StateOpen, true},
		"open to closed":         {campaign.StateOpen, campaign.StateClosed, true},
		"closed to archived":     {campaign.StateClosed, campaign.StateArchived, true},
		"draft to discarded":     {campaign.StateDraft, campaign.StateDiscarded, true},
		"open to discarded":      {campaign.StateOpen, campaign.StateDiscarded, true},

		// Skipping commit would leave the expected table unwritten, so the
		// reconciler would have nothing to converge toward.
		"draft to open":          {campaign.StateDraft, campaign.StateOpen, false},
		// Closed keeps instances alive for forensics; archiving destroys them.
		// Reopening after archive would silently hand out empty environments.
		"archived to open":       {campaign.StateArchived, campaign.StateOpen, false},
		"discarded to committed": {campaign.StateDiscarded, campaign.StateCommitted, false},
		"closed to open":         {campaign.StateClosed, campaign.StateOpen, false},
		"same state":             {campaign.StateOpen, campaign.StateOpen, false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, testCase.allowed, testCase.from.CanTransitionTo(testCase.to))
		})
	}
}

func TestTransitionToAdvancesOrRejects(t *testing.T) {
	subject := campaign.Campaign{ID: "spring25", State: campaign.StateDraft}

	require.NoError(t, subject.TransitionTo(campaign.StateCommitted))
	require.Equal(t, campaign.StateCommitted, subject.State)

	err := subject.TransitionTo(campaign.StateArchived)
	require.ErrorIs(t, err, campaign.ErrInvalidTransition)
	require.Equal(t, campaign.StateCommitted, subject.State, "a rejected transition must not mutate state")
}

func TestCampaignHasNoReadinessState(t *testing.T) {
	// Readiness is a projection over assignments, never a stored campaign
	// field. If someone adds StateReady or StatePreparing, the first shadow
	// state machine is back.
	for _, state := range campaign.AllStates() {
		require.NotEqual(t, campaign.State("ready"), state)
		require.NotEqual(t, campaign.State("preparing"), state)
	}
	require.Len(t, campaign.AllStates(), 6)
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -run TestCampaign -v
```

Expected: 编译失败，`undefined: campaign.StateDraft`

- [ ] **Step 3：写实现**

Create `internal/core/campaign/campaign.go`:

```go
package campaign

import (
	"errors"
	"fmt"
	"time"
)

var ErrInvalidTransition = errors.New("invalid campaign transition")

// State deliberately has no "preparing" or "ready" member. Whether every
// assignment converged is a projection over the assignments table, not a field
// anyone writes. A writable readiness field is how the first shadow state
// machine grew in the previous system.
type State string

const (
	StateDraft     State = "draft"
	StateCommitted State = "committed"
	StateOpen      State = "open"
	StateClosed    State = "closed"
	StateArchived  State = "archived"
	StateDiscarded State = "discarded"
)

// allowedTransitions is the whole state machine. closed keeps instances alive
// for forensics; only archived destroys them, and neither can be undone.
var allowedTransitions = map[State][]State{
	StateDraft:     {StateCommitted, StateDiscarded},
	StateCommitted: {StateOpen, StateDiscarded},
	StateOpen:      {StateClosed, StateDiscarded},
	StateClosed:    {StateArchived, StateDiscarded},
	StateArchived:  nil,
	StateDiscarded: nil,
}

func AllStates() []State {
	return []State{StateDraft, StateCommitted, StateOpen, StateClosed, StateArchived, StateDiscarded}
}

func (s State) CanTransitionTo(next State) bool {
	for _, candidate := range allowedTransitions[s] {
		if candidate == next {
			return true
		}
	}
	return false
}

type Campaign struct {
	ID            string
	Name          string
	State         State
	WindowOpenAt  time.Time
	WindowCloseAt time.Time
	Version       int64
}

func (c *Campaign) TransitionTo(next State) error {
	if !c.State.CanTransitionTo(next) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, c.State, next)
	}
	c.State = next
	return nil
}
```

- [ ] **Step 4：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 全部 PASS

- [ ] **Step 5：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add internal/core/campaign/campaign.go internal/core/campaign/campaign_test.go
git commit -m "feat(core): Campaign 五态状态机

没有 preparing/ready——就绪度是对 assignments 的投影查询，不是可写字段。
测试显式断言这两个态不存在，防止第一层影子重新长出来。

closed 保留实例供取证，archived 才销毁；两者均不可逆。"
```

---

## Task 5：`Decide` 纯函数与穷举动作表

本计划的核心。整个设计的正确性押在这个函数上：它无 IO、无时钟、无随机，因此可以穷举测试。

**Files:**
- Create: `internal/core/campaign/action.go`
- Create: `internal/core/campaign/decide.go`
- Create: `internal/core/campaign/decide_test.go`

- [ ] **Step 1：写失败的测试——动作表逐行**

Create `internal/core/campaign/decide_test.go`:

```go
package campaign_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

var (
	reconcileNow = time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	beforeNow    = reconcileNow.Add(-time.Minute)
	afterNow     = reconcileNow.Add(time.Minute)
)

func pendingAssignment() campaign.Assignment {
	return campaign.Assignment{
		ID:                 "assign-1",
		CampaignID:         "spring25",
		TeamID:             "team-a",
		ScenarioRevisionID: "sha256:abc123",
		TopologyName:       "cf-spring25-team-a-6ca13d52-g0",
		ReadyDeadlineAt:    afterNow,
	}
}

func statusWith(phase campaign.Phase, conditions ...campaign.Condition) *campaign.TopologyStatus {
	return &campaign.TopologyStatus{Phase: phase, Conditions: conditions}
}

func TestDecideActionTable(t *testing.T) {
	readyOutcome := campaign.OutcomeReady

	for name, testCase := range map[string]struct {
		assignment    campaign.Assignment
		observed      *campaign.TopologyStatus
		campaignState campaign.State
		rebuildBudget int
		expected      campaign.Action
	}{
		"topology absent before deadline creates it": {
			assignment:    pendingAssignment(),
			observed:      nil,
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCreate},
		},
		"topology gone is the same as absent": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseGone),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCreate},
		},
		"converging before deadline waits": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseConverging),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionWait},
		},
		"ready commits the ready outcome": {
			assignment: pendingAssignment(),
			observed: statusWith(campaign.PhaseReady,
				campaign.Condition{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCommitReady},
		},
		"assertion failure carries the author message": {
			assignment: pendingAssignment(),
			observed: statusWith(campaign.PhaseConverging,
				campaign.Condition{
					Type:    campaign.ConditionAsserted,
					Status:  campaign.ConditionFalse,
					Reason:  "CheckFailed",
					Message: "edge 不应能连到 core:5432，但连上了",
				}),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureAssertionFailed,
				FailureMessage: "edge 不应能连到 core:5432，但连上了",
			},
		},
		"failed within budget rebuilds at the next generation": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseFailed),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionRebuild, NextGeneration: 1},
		},
		"failed at budget commits rebuild exhausted": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Generation = 2
				return a
			}(),
			observed:      statusWith(campaign.PhaseFailed),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureRebuildExhausted,
				FailureMessage: "topology converge failed and the rebuild budget is exhausted",
			},
		},
		"past deadline commits a timeout": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.ReadyDeadlineAt = beforeNow
				return a
			}(),
			observed:      statusWith(campaign.PhaseConverging),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureTimeout,
				FailureMessage: "assignment did not reach ready before its deadline",
			},
		},
		"terminal assignment in an archived campaign is destroyed": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseReady),
			campaignState: campaign.StateArchived,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionDestroy},
		},
		"terminal assignment in a closed campaign is left alone": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseReady),
			campaignState: campaign.StateClosed,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionWait},
		},
		"terminal assignment already gone needs no destroy": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseGone),
			campaignState: campaign.StateArchived,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionWait},
		},
	} {
		t.Run(name, func(t *testing.T) {
			actual := campaign.Decide(campaign.DecisionInput{
				Assignment:    testCase.assignment,
				Observed:      testCase.observed,
				CampaignState: testCase.campaignState,
				RebuildBudget: testCase.rebuildBudget,
				Now:           reconcileNow,
			})
			require.Equal(t, testCase.expected, actual)
		})
	}
}

func TestReadyWinsOverAnExpiredDeadline(t *testing.T) {
	// A topology that converged before the deadline must not be failed by a
	// reconciler pass that happens to run after it. Otherwise a slow scan turns
	// working environments into failures.
	assignment := pendingAssignment()
	assignment.ReadyDeadlineAt = beforeNow

	action := campaign.Decide(campaign.DecisionInput{
		Assignment: assignment,
		Observed: statusWith(campaign.PhaseReady,
			campaign.Condition{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}),
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	})

	require.Equal(t, campaign.Action{Kind: campaign.ActionCommitReady}, action)
}

func TestAssertionFailureWinsOverTheDeadline(t *testing.T) {
	// Both are terminal failures, but assertion_failed carries the scenario
	// author's message while timeout carries nothing. Prefer the diagnosable one.
	assignment := pendingAssignment()
	assignment.ReadyDeadlineAt = beforeNow

	action := campaign.Decide(campaign.DecisionInput{
		Assignment: assignment,
		Observed: statusWith(campaign.PhaseConverging,
			campaign.Condition{
				Type:    campaign.ConditionAsserted,
				Status:  campaign.ConditionFalse,
				Message: "portal /health 未就绪：exit=7",
			}),
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	})

	require.Equal(t, campaign.FailureAssertionFailed, action.FailureClass)
	require.Equal(t, "portal /health 未就绪：exit=7", action.FailureMessage)
}

func TestDecideIsPure(t *testing.T) {
	// Calling twice with the same input must return the same action and must not
	// mutate the input. The reconciler relies on this to run without leader
	// election: two instances deciding concurrently is harmless.
	assignment := pendingAssignment()
	observed := statusWith(campaign.PhaseConverging)
	input := campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      observed,
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	}

	first := campaign.Decide(input)
	second := campaign.Decide(input)

	require.Equal(t, first, second)
	require.Equal(t, assignment, input.Assignment)
	require.Equal(t, campaign.PhaseConverging, observed.Phase)
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -run TestDecide -v
```

Expected: 编译失败，`undefined: campaign.Decide`

- [ ] **Step 3：写 Action 类型**

Create `internal/core/campaign/action.go`:

```go
package campaign

import "time"

type ActionKind string

const (
	// ActionWait means the observed state is acceptable and time has not run
	// out. It is the only action that does nothing.
	ActionWait ActionKind = "wait"
	// ActionCreate applies the topology for the first time this generation.
	ActionCreate ActionKind = "create"
	// ActionRebuild destroys the current generation and applies the next one.
	ActionRebuild ActionKind = "rebuild"
	// ActionCommitReady writes the ready outcome. Terminal.
	ActionCommitReady ActionKind = "commit_ready"
	// ActionCommitFailed writes the failed outcome with a class and a message.
	// Terminal.
	ActionCommitFailed ActionKind = "commit_failed"
	// ActionDestroy releases the topology of an already terminal assignment.
	ActionDestroy ActionKind = "destroy"
)

// Action is what the reconciler should do about one assignment this pass. It
// carries no side effects; the executor interprets it.
type Action struct {
	Kind           ActionKind
	FailureClass   FailureClass
	FailureMessage string
	NextGeneration int
}

// DecisionInput aggregates everything Decide is allowed to look at. Anything
// absent from this struct cannot influence the decision, which is what makes
// the function exhaustively testable.
type DecisionInput struct {
	Assignment Assignment
	// Observed is nil when the topology does not exist at all.
	Observed      *TopologyStatus
	CampaignState State
	RebuildBudget int
	Now           time.Time
}
```

- [ ] **Step 4：写 Decide 实现**

Create `internal/core/campaign/decide.go`:

```go
package campaign

// Decide maps expected state plus observed state to the single action the
// reconciler should take for one assignment. It performs no IO, reads no clock
// and mutates nothing, so two reconciler instances deciding concurrently is
// harmless and no leader election is needed.
//
// Ordering matters and is deliberate:
//
//  1. Terminal assignments only ever need cleanup.
//  2. Ready wins over everything, including an expired deadline: a topology
//     that converged in time must not be failed by a late scan.
//  3. An evaluated assertion failure wins over the deadline, because it carries
//     the scenario author's own message while a timeout carries nothing.
//  4. Only then does the deadline apply.
func Decide(in DecisionInput) Action {
	if in.Assignment.IsTerminal() {
		return decideTerminal(in)
	}

	if in.Observed != nil && in.Observed.IsReady() {
		return Action{Kind: ActionCommitReady}
	}

	if in.Observed != nil && in.Observed.AssertionFailed() {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureAssertionFailed,
			FailureMessage: in.Observed.AssertionMessage(),
		}
	}

	if !in.Now.Before(in.Assignment.ReadyDeadlineAt) {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureTimeout,
			FailureMessage: "assignment did not reach ready before its deadline",
		}
	}

	if in.Observed == nil || in.Observed.Phase == PhaseGone {
		return Action{Kind: ActionCreate}
	}

	if in.Observed.Phase == PhaseFailed {
		if in.Assignment.Generation < in.RebuildBudget {
			return Action{Kind: ActionRebuild, NextGeneration: in.Assignment.Generation + 1}
		}
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureRebuildExhausted,
			FailureMessage: "topology converge failed and the rebuild budget is exhausted",
		}
	}

	return Action{Kind: ActionWait}
}

// decideTerminal handles assignments that already have an outcome. Their
// topologies survive until the campaign is archived, so that a closed campaign
// still allows forensics on what the teams did.
func decideTerminal(in DecisionInput) Action {
	if in.CampaignState != StateArchived {
		return Action{Kind: ActionWait}
	}
	if in.Observed == nil || in.Observed.Phase == PhaseGone {
		return Action{Kind: ActionWait}
	}
	return Action{Kind: ActionDestroy}
}
```

- [ ] **Step 5：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 全部 PASS，包含动作表的 11 个子测试

- [ ] **Step 6：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add internal/core/campaign/action.go internal/core/campaign/decide.go internal/core/campaign/decide_test.go
git commit -m "feat(core): Decide 纯函数与穷举动作表

整个设计的正确性押在这个函数上：无 IO、无时钟、无随机，因此可穷举测试，
也因此两个 reconciler 实例并发决策无害，不需要 leader 选举。

三条排序是刻意的：ready 胜过过期 deadline（收敛及时的实例不能被晚到的
扫描判失败）；已评估的断言失败胜过 deadline（前者带赛题作者的原文，后者
什么都不带）；terminal 实例留到 archive 才销毁，让 closed 期间可取证。"
```

---

## Task 6：孤儿检测与 deadline 分层校验

两个不变式函数。孤儿检测让「作业丢失导致资源泄漏」这类问题可被发现；deadline 分层校验把历史上最贵的那条学费固化成编译期之外的运行期约束。

**Files:**
- Create: `internal/core/campaign/invariant.go`
- Create: `internal/core/campaign/invariant_test.go`

- [ ] **Step 1：写失败的测试**

Create `internal/core/campaign/invariant_test.go`:

```go
package campaign_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestOrphanTopologiesSubtractsTheExpectedSet(t *testing.T) {
	expected := []campaign.Assignment{
		{TopologyName: "cf-spring25-team-a-6ca13d52-g0"},
		{TopologyName: "cf-spring25-team-b-6ca13d52-g1"},
	}
	managed := []string{
		"cf-spring25-team-a-6ca13d52-g0",
		"cf-spring25-team-b-6ca13d52-g0", // superseded generation, still around
		"cf-spring25-team-b-6ca13d52-g1",
		"cf-spring25-team-c-6ca13d52-g0", // no assignment claims it
	}

	orphans := campaign.OrphanTopologies(managed, expected)

	require.Equal(t, []string{
		"cf-spring25-team-b-6ca13d52-g0",
		"cf-spring25-team-c-6ca13d52-g0",
	}, orphans)
}

func TestOrphanTopologiesIgnoresUnmanagedNames(t *testing.T) {
	// A topology without the prefix belongs to someone else — a developer
	// running sysbox by hand, another tool. Reporting it as our orphan would
	// invite deleting other people's work.
	orphans := campaign.OrphanTopologies(
		[]string{"my-debug-lab", "cf-spring25-team-a-6ca13d52-g0"},
		nil,
	)
	require.Equal(t, []string{"cf-spring25-team-a-6ca13d52-g0"}, orphans)
}

func TestOrphanTopologiesReturnsEmptyNotNilWhenNothingIsOrphaned(t *testing.T) {
	orphans := campaign.OrphanTopologies(nil, nil)
	require.Empty(t, orphans)
}

func TestValidateDeadlineLayeringRequiresTheInnermostToExpireFirst(t *testing.T) {
	// The lesson behind this test: a check declaring a 10s timeout once ran for
	// 133.5s because the outer client budget expired first, and the error the
	// operator got was "polling limit reached" — carrying no information about
	// what actually failed.
	require.NoError(t, campaign.ValidateDeadlineLayering(
		10*time.Second,
		12*time.Second,
		30*time.Minute,
	))

	for name, testCase := range map[string]struct {
		check, topology, assignment time.Duration
	}{
		"topology not longer than check":    {10 * time.Second, 10 * time.Second, 30 * time.Minute},
		"assignment shorter than topology":  {10 * time.Second, 12 * time.Second, 11 * time.Second},
		"check budget is zero":              {0, 12 * time.Second, 30 * time.Minute},
		"assignment budget is negative":     {10 * time.Second, 12 * time.Second, -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			err := campaign.ValidateDeadlineLayering(testCase.check, testCase.topology, testCase.assignment)
			require.ErrorIs(t, err, campaign.ErrDeadlineLayering)
		})
	}
}
```

- [ ] **Step 2：运行测试确认失败**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -run 'TestOrphan|TestValidateDeadline' -v
```

Expected: 编译失败，`undefined: campaign.OrphanTopologies`

- [ ] **Step 3：写实现**

Create `internal/core/campaign/invariant.go`:

```go
package campaign

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrDeadlineLayering = errors.New("deadline layering violated")

// OrphanTopologies returns the managed topologies that no expected assignment
// claims, sorted for stable reporting. Names without TopologyNamePrefix belong
// to someone else and are never reported.
//
// It reports rather than deletes: an orphan may be a superseded generation
// still being kept for forensics, or a human debugging by hand.
func OrphanTopologies(managed []string, expected []Assignment) []string {
	claimed := make(map[string]bool, len(expected))
	for _, assignment := range expected {
		claimed[assignment.TopologyName] = true
	}

	orphans := make([]string, 0, len(managed))
	for _, name := range managed {
		if !strings.HasPrefix(name, TopologyNamePrefix) {
			continue
		}
		if claimed[name] {
			continue
		}
		orphans = append(orphans, name)
	}

	sort.Strings(orphans)
	return orphans
}

// ValidateDeadlineLayering enforces that the innermost budget expires first, so
// that the layer reporting the failure is the one that knows the most about it.
//
// The scenario's own check timeout must expire before the topology's convergence
// budget, which must expire before the assignment's readiness deadline. When the
// order is inverted, the operator receives the outermost layer's generic error
// and the actual cause is lost.
func ValidateDeadlineLayering(checkTimeout, topologyBudget, assignmentBudget time.Duration) error {
	if checkTimeout <= 0 {
		return fmt.Errorf("%w: check timeout must be positive, got %s", ErrDeadlineLayering, checkTimeout)
	}
	if topologyBudget <= checkTimeout {
		return fmt.Errorf("%w: topology budget %s must exceed check timeout %s",
			ErrDeadlineLayering, topologyBudget, checkTimeout)
	}
	if assignmentBudget <= topologyBudget {
		return fmt.Errorf("%w: assignment budget %s must exceed topology budget %s",
			ErrDeadlineLayering, assignmentBudget, topologyBudget)
	}
	return nil
}
```

- [ ] **Step 4：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./internal/core/campaign/ -v
```

Expected: 全部 PASS

- [ ] **Step 5：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add internal/core/campaign/invariant.go internal/core/campaign/invariant_test.go
git commit -m "feat(core): 孤儿检测与 deadline 分层校验

OrphanTopologies 只报告不删除：孤儿可能是留作取证的旧 generation，也可能
是有人在手工调试。无 cf- 前缀的一律不认领。

ValidateDeadlineLayering 把最贵的那条学费固化：声明 10s 的检查曾实际跑
133.5s，因为外层预算先到点，运维拿到的错误是 polling limit reached，不含
任何有用信息。要求 check < topology < assignment。"
```

---

## Task 7：队列禁令与全量验证

`core` 的纯度闸门已在 Task 2 与第一个 core 文件同批落地。本任务补上第二道架构约束——`core` 不得 import 任何队列——并做全仓库的收尾验证。

**Files:**
- Modify: `tests/architecture/boundaries_test.go`

- [ ] **Step 1：写测试**

在 `tests/architecture/boundaries_test.go` 中，`TestCoreImportsOnlyTheStandardLibrary`（Task 2 加的）之后插入：

```go
func TestCoreDoesNotImportAQueue(t *testing.T) {
	// The previous system advanced state through River jobs, where JobSnooze
	// decrements attempt and MaxAttempts becomes unreachable. State advances by
	// reconciliation now; queues carry side effects only, in adapter.
	for path, imports := range packageImports(t, filepath.Join("internal", "core")) {
		for _, imported := range imports {
			require.NotContainsf(t, imported, "river", "%s imports %s", path, imported)
		}
	}
}
```

- [ ] **Step 2：运行测试确认通过**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && go test ./tests/architecture/ -run TestCore -v
```

Expected: `TestCoreImportsOnlyTheStandardLibrary`（Task 2 加的）与 `TestCoreDoesNotImportAQueue` 两个都 PASS

- [ ] **Step 3：全量验证**

Run:
```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield && gofmt -l cmd internal tools tests && go build ./... && go test ./...
```

Expected: `gofmt -l` 无输出；编译通过；全部测试 PASS（既有 postgres 测试若因缺 `CYBERFIELD_TEST_DATABASE_URL` 而 skip 属正常）

- [ ] **Step 4：提交**

```bash
cd /home/jiandong/workspace/oslab/sysarmor/sysfield-project/cyberfield
git add tests/architecture/boundaries_test.go
git commit -m "test(architecture): core 不得 import 任何队列

旧系统用 River 作业推进状态，而 JobSnooze 递减 attempt 使 MaxAttempts
永不可达。状态推进现在只靠收敛，队列只在 adapter 层承载不可丢的副作用。

core 只 import 标准库这道闸已在 TopologyStatus 那批随第一个 core 文件
落地。"
```

---

## 完成标准

- [ ] `api/sysbox.v1.yaml` 存在，四个契约测试通过
- [ ] `internal/core/campaign` 六个源文件，全部测试通过且**只 import 标准库**
- [ ] `Decide` 动作表 11 个子测试 + 3 个性质测试通过
- [ ] `go build ./...` 与 `go test ./...` 全绿（旧代码一行未改，一行未删）
- [ ] `gofmt -l cmd internal tools tests` 无输出
- [ ] 七次提交，每次单独可回退

## 交付后的下一步

1. **把 `api/sysbox.v1.yaml` 交给 sysbox 侧**——`x-cyberfield-status: pending` 标注的四项是它们的实现清单，这是解除 P4 阻塞的唯一路径。
2. 下一份计划：`internal/core/scenario` + `internal/core/canary`（同样零 IO，同样可完全独立于 sysbox 完成）。
3. 再下一份：`app/` + `adapter/` + store + 迁移，届时才开始删除旧代码。
