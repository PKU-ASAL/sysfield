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
