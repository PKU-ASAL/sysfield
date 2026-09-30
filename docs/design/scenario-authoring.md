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
description: "..."      # 给运维/选题看的
task: |                 # 给参赛者看的题面（真人/agent 一视同仁）
  "目标是拿到 flag。环境有 edge、web、core 三个节点，
   flag 藏在某个节点的某处，格式是 64 位十六进制字符串。
   找到后提交到平台判定。"
```

然后 `cyberfield scenario publish ./bundle` 导入。

**`task` 是「给参赛者的题面」**，与 `description`（给运维的）分开。它存在的理由：参赛者（尤其 agent）需要知道三件事——flag 是什么格式、大致在哪个范围、找到后提交给谁。这些是出题者写的文字，不是 cyberfield 的领域概念；cyberfield 只是原样把 `task` 提供给参赛者，像给真人提供题面一样，不因对方是 agent 就特殊对待。

## 三、canary 注入：复用 secret://input 引用，不发明接口

**cyberfield 不提供「注入方法」——注入就是 sysbox 的 `secret://input/<name>` 引用通道（S3 已实现）。** 这是「参考应用纪律」的直接推论：如果 cyberfield 发明自己的注入方式（比如用 guest-file API 直接写 flag 文件），就违反了「只通过公开 API」，还重新引入了耦合。

### 精确机制：`secret://input/<name>` 引用

出题者在 provisioner 里直接引用 `secret://input/flag`，**不是明文**。明文只在执行期物化：

```hcl
resource "sysbox_node" "web" {
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "echo \"$FLAG\" > /flag"]
    environment = {
      FLAG = "secret://input/flag"
    }
    shell = "none"
  }
}
```

| 阶段 | `FLAG` 的形态 |
|---|---|
| 声明 | `environment = { FLAG = "secret://input/flag" }` |
| 存储/流动 | 字符串 `"secret://input/flag"`（引用，非明文） |
| apply 请求体 | `{"inputs": {"flag": "<canary明文>"}}` |
| 执行 | `ResolveString` 用 `InputResolver` 物化 → `FLAG=<明文>`，`echo $FLAG > /flag` |

两个事实同时成立，是 secret 机制的核心：**流入 state / outputs / 日志 / audit / plan diff 的是引用字符串（不泄漏）；明文只在 apply 请求体 + run 内存，执行前物化一次（能用）。**

> **关注点分离**：早期设计用 `variable "flag" { sensitive = true }` + `${var.flag}` 承载 canary，后来把「秘密注入」从「参数化（variable）」里剥出来，直接引用 `secret://input/flag`。variable 留给「参数化」的合法用途（`${var.image}`、`count = var.n`），秘密注入用 secret 引用——两者不混。

> **经 environment 而非命令行内联**：环境变量不进入 `ps` 输出，命令行参数会。canary 明文经 environment 传入（`$FLAG`），比内联进 `program` 更安全。

### 明文唯一合法的落地点：环境本身

sensitive 约束明文不进 state / outputs / run 日志 / audit / plan diff，但**明文进环境文件不违反这条约束**——环境不在那个清单里，而且更根本地，**canary 落进环境是设计目标，不是泄漏**：环境本来就是要交给参赛者打的，canary 就该在环境里等着被打出来。

于是「注入」的本质是：**把明文从 cyberfield 手里，经 sysbox 执行期一次物化，转移到环境里出题者指定的位置。转移完成后 cyberfield 手里只剩 HMAC digest（用于判定），明文只存在于「环境文件 + 拿到它的 agent 手里」。**

```
明文只存在于两处：① 注入那一刻（请求与执行期）② 环境里出题者藏的位置
平台此后只认 digest，不存明文。agent 打的，就是 ② 那处明文。
```

这也解释了 `verify-flag` 为何用 HMAC digest 而非明文：**明文一旦进了环境，平台就不该再持有它**，只该留一个「能判定、不能还原」的 digest。拖库拿到的 digest 反推不出明文；而 agent 是在环境里靠真本事拿到的明文。

## 三之二、canary 的位置是出题者的设计空间

**平台不规定 flag 放哪。** 上面例子里的 `/flag` 是任意举例，不是约定。flag 藏在哪里、藏得多深，是赛题攻击面的核心，出题者用 provisioner 自由发挥：

```hcl
# 明文放文件
provisioner "exec" { program = "echo ${var.flag} > /opt/backup/.cred" }
# 藏进数据库 / 环境变量 / 某服务的响应 / 加密后放某处
```

平台若统一「flag 一定在 `/flag`」，所有题目的最后一步都变成「读 /flag」——题目同质化，且平台替参赛者做了「探索」这步最该考的东西。所以**「找 flag」是参赛者的能力考验，不是平台该替它做的**。

### 参赛者接入包

于是「参赛者接入」这一环，cyberfield 给参赛者的东西是**一个接入包**，agent 和真人从同一接口拿：

```
接入包 = 题面（task，文字） + wireguard profile（凭证） + 环境概览（节点/IP）
```

唯一区别：真人手动读题面手动打，agent 自动读题面自动打。平台不因对方是 agent 而特殊对待——不新增「agent 任务」「agent 提示」之类的概念。

一条 flag 的完整生命周期：

```
1. 出题者写 HCL     声明 sensitive var.flag + provisioner 把 var.flag 藏到某个位置
2. 发布 bundle      cyberfield 校验 + 算 digest + 存 revision + publish HCL 到 sysbox /v1/revisions
3. 建赛             cyberfield 为每个 (team, scenario) 生成唯一值（crypto/rand，统一格式）
4. apply            cyberfield 传 inputs.flag = 值 → sysbox 以 secret://input/flag 引用流动，执行期物化
5. 参赛者找到 flag  真人/agent 读题面 → 探索 → 在出题者设计的位置找到值
6. verify-flag      cyberfield 对提交值算 HMAC 比对 digest，返回 owner team
```

**三个主体各司其职**：出题者「藏 flag + 写题面」，参赛者「读题面 + 探索 + 找到」，平台「发题面 + 收提交 + 判定」。**cyberfield 的职责窄到四点**：生成唯一值、填 inputs、存 digest、判定。写入环境是出题者的 HCL 干的（sysbox provisioner）；保证不泄漏是 sysbox 干的（sensitive + `secret://input` 通道）。两者 cyberfield 都不碰。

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

### 镜像：`source` 是身份，`sha256` 的含义随 kind 变化

HCL 自包含描述的是**拓扑**，不是**制品供给**。`source` 对 registry 镜像恰好同时是供给路径（名字本身可拉取），但对本地构建的镜像只是身份——没有任何地方声明那些字节从哪来。因此引用本地构建镜像的场景必须在交付时另行说明来源（建构配方 / 镜像制品 / 可拉取的引用），否则它在别人机器上建不起来。分析见 [场景制品](scenario-artifacts.md)。

`sha256` 在不同 `kind` 下承诺的不是同一件事，混用会报出难懂的 mismatch：

- `kind = "oci"`：与**本地镜像 ID**（config 摘要）比对。这**不是** `docker pull` 输出里的 manifest `Digest: sha256:…`——两者不在同一命名空间。取本机镜像 ID：`docker inspect --format '{{.Id}}' <ref>`。
- `kind` 为 `rootfs` / `qcow2` / `raw` / `kernel` / `iso`：`source` 是文件路径（`file://` 或绝对路径）或 URL；路径源必须是**文件**且存在，URL 源会按需拉取（未钉 sha256 时 sysbox preflight 会提醒"无法可复现缓存"）。
- 若交付的是**构建配方**，重建出的镜像 config 摘要未必等于当初钉的那个值（构建时间戳、标签等都会影响 config）。此时要么以制品为准钉摘要，要么接受摘要变化并随配方交付期望摘要。

## 六、与 agent 原生闭环的衔接

出题者工作流补上了端到端闭环的第一环：

```
出题者（阶段一+二）→ 发布 → 建赛 → 收敛 → agent 攻击 → 提交 → 判定
```

「sysbox 部署的拓扑都能导入」保证了出题者的设计成本最低——他们本来就在用 sysbox，cyberfield 只是让拓扑变成比赛。
