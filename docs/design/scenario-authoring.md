# 赛题 Authoring 与 Canary 注入

日期：2026-09-05
状态：待评审

本文回答「出题者怎么设计题目」，以及「canary 怎么注入」。核心原则一句话：**出题者的题目 = 一个标准 sysbox project + 一层薄薄的比赛元数据。前者用 sysbox 的全部能力，后者只声明「比赛侧需要知道什么」。cyberfield 不发明任何 sysbox 没有的机制。**

## 一、定位：sysbox 部署的拓扑就是赛题的载体

出题者不需要学 cyberfield 的任何概念来设计题目。一个能用 `sysbox up ./project` 部署、自测通过的拓扑，天然就是一道赛题——因为它已经包含了攻击面（节点、服务、网络策略）。cyberfield 只是在它外面包一层「比赛」：队伍、时间窗、canary。

因此「导入」是：**上传一个 bundle 目录**，其中 `sysbox/` 子目录就是那个标准 sysbox project，其余是比赛侧元数据。

## 二、出题者工作流：两阶段

### 阶段一：用 sysbox 设计拓扑（纯 sysbox 体验，cyberfield 不介入）

出题者写 `sysbox/main.hcl`，用 sysbox 的完整词汇：`resource`（节点、镜像、网络）、`provisioner`（装配）、`check`/`assert`（自检），外加一个 `sensitive` 变量承载 flag：

```hcl
variable "flag" {
  type      = string
  sensitive = true
}

resource "sysbox_node" "web" {
  image     = "nginx"
  provisioner "exec" {
    program = "echo ${var.flag} > /flag"
  }
}

check "web_serves" {
  data "sysbox_exec" "health" {
    node = sysbox_node.web
    argv = ["/usr/bin/curl", "-fsS", "http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.health.exit_code == 0
    error_message = "web 未就绪"
  }
}
```

然后 `sysbox up ./sysbox` 本地自测——出题者能脱离 cyberfield 独立开发与验证，这正是「sysbox 是产品、cyberfield 是参考应用」的直接推论。这一步**不出现任何 cyberfield 概念**。

### 阶段二：叠加比赛元数据

补两个文件，把 sysbox project 包成 bundle：

```yaml
# canary.yaml —— 比赛侧唯一需要声明的东西
canary:
  variable: flag        # 对应 HCL 里的 sensitive variable 名

# metadata.yaml
name: "Stratovarius 反序列化"
difficulty: medium
```

然后 `cyberfield scenario publish ./bundle` 导入。

## 三、canary 注入：复用 sensitive 变量，不发明接口

**cyberfield 不提供「注入方法」——注入就是 sysbox 的 `sensitive` 变量通道（S3 已实现）。** 这是「参考应用纪律」的直接推论：如果 cyberfield 发明自己的注入方式（比如用 guest-file API 直接写 flag 文件），就违反了「只通过公开 API」，还重新引入了耦合。

### 精确机制：`secret://input/<name>` 引用

sysbox 的 sensitive 变量绑定为 `secret://input/<name>` 引用，**不是明文**。明文只在执行期物化：

```hcl
variable "flag" {
  type      = string
  sensitive = true
}

resource "sysbox_node" "web" {
  provisioner "exec" {
    program = "echo ${var.flag} > /flag"
  }
}
```

| 阶段 | `var.flag` 的形态 |
|---|---|
| 声明 | `variable "flag" { sensitive = true }` |
| 绑定（`VariableBindings`） | 字符串 `"secret://input/flag"`（引用，非明文） |
| HCL 求值 | `echo ${var.flag}` → `echo secret://input/flag` |
| apply 请求体 | `{"inputs": {"flag": "<canary明文>"}}` |
| 执行（`resource_node.go:622`） | `ResolveString` 用 `InputResolver` 物化 → `echo <明文> > /flag` |

两个事实同时成立，是 sensitive 机制的核心：**流入 state / outputs / 日志 / audit / plan diff 的是引用字符串（不泄漏）；明文只在 apply 请求体 + run 内存，执行前物化一次（能用）。**

一条 flag 的完整生命周期：

```
1. 出题者写 HCL     声明 sensitive var.flag + provisioner 把 var.flag 写到 /flag
2. 发布 bundle      cyberfield 校验 + 算 digest + 存 revision + publish HCL 到 sysbox /v1/revisions
3. 建赛             cyberfield 为每个 (team, scenario) 生成唯一值（crypto/rand，统一格式）
4. apply            cyberfield 传 inputs.flag = 值 → sysbox 以 secret://input/flag 引用流动，执行期物化
5. 参赛者找到 flag  真人/agent 在环境里读到 /flag 的值
6. verify-flag      cyberfield 对提交值算 HMAC 比对 digest，返回 owner team
```

**cyberfield 的职责窄到四点**：生成唯一值、填 inputs、存 digest、判定。写入环境是出题者的 HCL 干的（sysbox provisioner）；保证不泄漏是 sysbox 干的（sensitive + `secret://input` 通道）。两者 cyberfield 都不碰。

## 四、canary.yaml 的边界要收得很紧

它**只声明「哪个变量是 canary」**，其余全部不声明：

| 它不声明 | 因为由谁决定 |
|---|---|
| 注入到哪里 | HCL 的 provisioner（出题者写） |
| 怎么进环境 | sysbox sensitive 通道 |
| 值是什么格式 | 统一 crypto/rand 随机值，不定制 |

canary.yaml 存在的唯一理由是：cyberfield 得知道 apply 时往 `inputs` 里哪个 key 填值。这就是「比赛侧元数据」的全部——一个变量名。

**MVP 决策**：canary 形态统一随机值（`core/canary.GenerateValue` 已实现，32 字节 crypto/rand hex），不做出题者自定义格式。格式定制是后续演化，不阻塞闭环。

## 五、bundle 结构与发布流程

```
scenario-bundle/
├── sysbox/              ← 标准 sysbox project（sysbox 只认这个）
│   ├── main.hcl
│   └── files/           ← provisioner 引用的静态文件（若有）
├── canary.yaml          ← 比赛侧：canary 变量名
├── observation.yaml     ← 比赛侧：观测关联（可选）
└── metadata.yaml        ← 比赛侧：名称、难度、描述
```

发布 = 上传 bundle → `core/scenario` 校验形状（`sysbox/` 非空）→ 算 digest → 不可变落库 → `adapter/sysbox` publish HCL 到 `/v1/revisions` 拿 sysbox 侧 revision。

**`sysbox/` 里的 HCL 是自包含的**：镜像用 `source` 指定、文件用 `env()` 引用或 provisioner 内联。revision 内容寻址单个 HCL blob 因此是完整的——不遗漏 `files/`（其内容经 provisioner 引用时已进 HCL 或 env）。

## 六、与 agent 原生闭环的衔接

出题者工作流补上了端到端闭环的第一环：

```
出题者（阶段一+二）→ 发布 → 建赛 → 收敛 → agent 攻击 → 提交 → 判定
```

「sysbox 部署的拓扑都能导入」保证了出题者的设计成本最低——他们本来就在用 sysbox，cyberfield 只是让拓扑变成比赛。
