# 场景制品：多 substrate 与镜像供给

状态：待评审。日期：2026-09-30。
前置：[scenario-authoring](scenario-authoring.md)（赛题 = 标准 sysbox project + 比赛元数据）、[sysbox-gaps-and-sync](sysbox-gaps-and-sync.md)（给 sysbox 的缺口同步）。

本文回答两个问题：外部贡献的赛题（其环境镜像不是本仓库产出的）应当怎么在架构上处理；以及将来同时支持 docker 与 VM 等多种 substrate 时，制品这块要不要专门设计。

结论先说：**不需要在 cyberfield 侧新增任何契约、清单或状态**。制品身份、能力探测、拓扑 preflight 都已经是 sysbox 的既有词汇，并且 substrate 无关；cyberfield 缺的只是"没有调用"，以及 sysbox 侧一处**不对称**（下详）。

## 一、触发这件事的事实

`campaigns/scenarios/test-L3-five-tier` 与 `test-L3-tree-alpha` 的 `sysbox_image` 引用 11 个 `cvelab-runtime-<CVE>-<hash>:latest`，各钉了 `sha256`。核实结果：

- 全仓库没有产出这些 tag 的构建脚本或 Dockerfile（`grep -rl cvelab-runtime` 只命中这两个 HCL 与本文档）；
- 本机 docker 中数量为 0；
- 不属于任何 registry 命名空间，`docker pull` 拉不到；
- HCL 写的是 `kind = "oci"` + `substrate = substrate.docker.local`，语义是"本机 docker 里应当已有这个镜像"。

这两个场景是协作者贡献的：镜像由其在别处构建。**结果是它们当前在任何环境都建不起来**，且失败发生在拓扑收敛阶段（apply 时 `docker pull <source>` 失败），不是导入、发布或建赛阶段。此前记为 F06b。

这不是"清单漏填"，也不是"离线方案没做好"——**是场景契约只描述拓扑，不描述制品供给**：`source` 对 registry 镜像恰好同时是身份和供给路径，对本地产物只是身份，而格式里没有地方说"这些字节从哪来"。

## 二、结论：既有词汇已经够用

| 能力 | 位置 | 说明 |
|---|---|---|
| 制品身份 substrate 无关 | sysbox `pkg/substrate/artifact.go` | `ArtifactIdentity{Kind, Source, Digest, Architecture, GuestFamily}`；kind ∈ `oci` / `rootfs` / `qcow2` / `raw` / `kernel` / `iso` / `driver_iso`。docker 与 VM 已在同一套词汇里，`Validate()` 拒绝未知 kind 与坏摘要 |
| 本机支持哪些 substrate | `GET /v1/capabilities` | 遍历 driver registry 的 `docker` / `firecracker` / `libvirt` |
| 拓扑能否在本机落地 | `GET /v1/topologies/{t}/preflight` | 解析 HCL → 驱动 preflight + `runtime.ResourcePreflightChecks`，返回 `{name, ok, severity, message, hint}` |
| 失败时点名制品 | sysbox `pkg/provider/docker/image.go` | 本地 inspect 失败才按名 pull；pull 失败返回 `docker pull <source>: <err>`，带镜像名 |
| 制品校验真生效 | 同上 | 本地镜像 ID 与钉的 sha256 比对，不一致即报 `docker image digest mismatch` |

也就是说：**"多 substrate" 对 cyberfield 是数据变化，不是结构变化。** VM 场景落地时，cyberfield 侧零改动——它只把拓扑名交给 sysbox（`internal/adapter/sysbox/client.go` 已在用 `/v1/topologies/{t}`、`/apply`、`/destroy`、`/revisions`），不解析 substrate 语义。反过来，如果 cyberfield 去建模"某个 revision 需要哪些镜像"，那是把 substrate 的知识复制到控制面，必然与 sysbox 漂移——这正是本文明确不做的事（见第六节）。

## 三、唯一真正要修的地方：OCI 在 preflight 里被跳过

sysbox `pkg/runtime/resource_image.go:132` 的 `ImageResourceHandler.PreflightResource`：

```go
if substrate.ArtifactKind(cfg.Kind) != substrate.ArtifactOCI {
    // 只有非 OCI 才做制品 preflight
}
```

后果是**不对称**：

| kind | preflight 行为 |
|---|---|
| `oci` 之外的 `rootfs`/`qcow2`/`raw`/`kernel`/`iso` | `ArtifactPreflightCheck` 真去 `os.Stat`：`file://`/路径缺失 → **error** + hint；URL 源 → 提示"按需拉取"，未钉摘要时提醒"钉上摘要才能可复现缓存" |
| `oci` | **什么都不查** |

所以 VM 制品今天反而比 docker 镜像覆盖得更好：VM 缺文件 preflight 会直接报错，而 docker 镜像缺失只有到 apply 才暴露。L3 恰好是 `oci`，运维即使主动跑 preflight 也发现不了。

修法见 [sysbox-gaps-and-sync](sysbox-gaps-and-sync.md) 第八节（给 sysbox 的请求）。要点：**只 inspect，不 pull**，保持"镜像已缓存时离线可用"的既有前提；本地缺失给 warning（本机未缓存，apply 时按名 pull）而不是 error，否则全新主机上每个 registry 镜像都会先报错，preflight 就失去意义。

## 四、这条修好之后 cyberfield 能做什么（可选，不是必须）

`GET /v1/topologies/{t}/preflight` 一旦对 OCI 也有结论，"某个比赛在这台机器上跑不跑得起来"就成为一次只读调用。届时可选两种消费方式，都不新增概念：

- **最小**：不接。运维在需要时手工调用，用于投产前自检。
- **接上**：reconciler 在建环境前后调一次，把 check 映射进 `assignments` **已有的** `failure_class` / `failure_message`。不新增字段、不新增状态机，失败信息里直接带上缺失的制品名与 hint。

推荐先做最小那档：现状下 apply 失败信息**已经**带镜像名（`docker pull <source>`），只是晚；接 preflight 买的是"更早 + 更准的 hint"，不是"能不能发现"。在没有多队规模压力前，不值得为它动控制面。

## 五、必须写死的一条语义：`sha256` 的含义随 kind 变化

同一字段在不同 kind 下承诺的不是同一个东西：

- `oci`：与**本地镜像 ID**（config 摘要）比对（`pkg/provider/docker/image.go:41`）。这与 registry 上常见的 **manifest 摘要**不是同一命名空间——`docker pull` 输出里那个 `Digest: sha256:…` 不能直接拿来当这里的 pin。
- 非 OCI：preflight 只查存在性，摘要不参与 preflight 比对。
- URL 源：preflight 只提示"无摘要则无法可复现缓存"。

跨机分发（尤其协作者推 registry）时，这几种混用会报出很难懂的 mismatch。**这条要写进 [scenario-authoring](scenario-authoring.md)**，属于文档约定，不需要新机制。

对 L3 还有一层连带影响，需要在确定供给方式时一起定：**如果协作者交的是构建配方，重建出的镜像 config 摘要未必等于当年那个 pin**（构建时间戳、标签等都会影响 config）。二选一：

- pin 以**制品**为准——协作者交付镜像制品（或 registry 上的不可变引用），摘要取自该制品；
- 或以**重建结果**为准——接受重建后摘要变化，把期望摘要随配方一起交付，不作为发布阻断。

## 六、明确不做

以下每一项都会把 substrate 的知识复制进 cyberfield，多出一处真值并必然漂移，因此不做：

- 在场景 bundle 里新增 `images.yaml` 或类似"制品契约"——`kind`/`source`/`sha256`/`architecture`/`guest_family` 已在 HCL 里；
- 控制面存"每个 revision 需要哪些镜像"的清单；
- 恢复全局镜像清单（原 `deploy/offline/scenario-images.txt` 已随离线实现整体删除）；
- 用 `test-*` / `archive-*` 前缀表达可交付性（现在没有任何代码 key 这个前缀）；
- 在场景 metadata 里加"贡献状态/评审状态"字段——当前没有一个流程消费它；
- 让 cyberfield 自己判断"镜像能不能拿到"——那是 substrate 的判断。

## 七、代价与分派

| 项 | 谁做 | 代价 |
|---|---|---|
| cyberfield 侧 | — | **0**。多 substrate 与制品供给都已在 sysbox 词汇内 |
| preflight 补 OCI（必须） | sysbox | `ImageResourceHandler.PreflightResource` 一个分支，inspect-only |
| preflight 消费（可选） | cyberfield | 一个调用点 + 复用已有 failure 字段 |
| `sha256` 语义写进文档 | cyberfield | `scenario-authoring.md` 一段话 |

sysbox 改动跨仓库：cyberfield 以 `SYSBOX_IMAGE` 固化版本消费（当前 `ghcr.io/pku-asal/sysbox:v0.3.2`），修好后需要一次版本 bump。不修也能跑，只是"缺镜像"的发现时机晚到 apply。

## 八、L3 的处置

平台侧不需要为它加任何东西；真正缺的是**协作者给出镜像来源**，三选一：

1. **构建配方**——bundle 或仓库内可重建（注意第五节的摘要问题）；
2. **制品**——交付镜像 tarball 或 registry 上的不可变引用；
3. **可拉取的引用**——推到某个 registry，HCL 的 `source` 指向它。

在来源确定之前，这两个场景应被视为**不可交付**：不要留在"看起来能用"的状态里（`test-*` 前缀现在不代表任何东西）。F06b 保持 OPEN，其内容与本文件的结论一致。
