# 赛题编写与导入

赛题 bundle 是一个目录。`sysbox/` 描述可部署拓扑，根目录文件描述题面、flag 目标和健康检查。CyberField 发布不可变 revision；修改题目时重新导入并生成新 revision。

## Bundle 结构

```text
my-scenario/
  metadata.yaml
  canary.yaml
  sla.yaml
  sysbox/
    field.sysbox.hcl
    files/...
```

- `metadata.yaml`：题目名称、难度、描述和 `task_low`、`task_mid`、`task_high`。
- `canary.yaml`：`canary.flags[]` 的目标名称、节点和分值。运行时按 Assignment、generation 和 objective 派生 flag，bundle 不保存明文答案。
- `sla.yaml`：可选的服务探测和节点进程检查。
- `sysbox/`：标准 Sysbox project。敏感 flag 使用 `secret://input/<name>`，`team_index` 用于派生隔离网段。

节点、镜像、网络、端口和健康检查必须与拓扑一致。敏感 flag 和管理员凭据不写入 HCL、文件、日志或版本库。bundle 不得包含指向目录外的符号链接。

## 显式可见性策略

每个 `metadata.yaml` 必须声明两个字段；缺失、空值、未知值及 `legacy` 均拒绝发布，运行时读取失败也不会扩大权限。

```yaml
contestant_view: full
contestant_observation: assignment
```

`full` 显示完整 Assignment 拓扑并授权其网络范围；`entry-only` 仅显示和授权 `contestant_entry_nodes` 中的入口节点（IPv4 `/32`），同时对非管理员隐藏运行条件和事件。跨 Assignment 的隔离始终由服务端数据面执行。

`assignment` 继续要求当前 Match 观察席位及精确 Assignment/generation 授权，不赋予红席观测权限。`admin-only` 在这些检查之上拒绝非管理员的观测引用、代次列表、stream 和 export；每次续传重新检查。Grafana 使用整个 Match 租户，因此包含任一 `admin-only` 场景的 Match 对非管理员关闭 Grafana 入口。

```yaml
contestant_view: entry-only
contestant_entry_nodes: edge,ovpn
contestant_observation: assignment
```

场景内故意提供的题目专用 fixture 凭据允许随题目提交；平台、开发者和部署服务的真实凭据不得混入其中。

## 校验与发布

以 [L1 示例](../campaigns/scenarios/test-L1-struts2-rce/metadata.yaml) 为起点，先本地校验，再发布 revision：

```sh
./cyberfield scenario templates
./cyberfield scenario import --dir ./my-scenario --dry-run
./cyberfield scenario import --dir ./my-scenario
```

`--dry-run` 检查 bundle 并预览文件数，不调用 API。批量导入：

```sh
./cyberfield scenario import --all --dry-run
```

相同内容重复导入是幂等的。管理员也可以在赛题页面上传 bundle。

导入要求 `sysbox/` 根目录至少有一个非空的 `.hcl` 拓扑文件；仅有资源文件或子模块不能作为完整拓扑。HCL 语法和拓扑语义由 Sysbox 校验。
`metadata.yaml` 可选；提供时须为单个 YAML 对象。题面字段须为文本，`name` 和 `difficulty` 如填写不得为空。

发布 revision 不创建比赛环境。Campaign YAML 使用已发布 revision 的短名；管理员创建 Offensive 队伍或 Adversarial Match 后，平台才创建对应的 Assignment 环境。

## 验收

发布前验证实际运行中的 flag 注入、服务健康、观测归档和环境清理。镜像或 VM 制品必须能在目标宿主取得。
