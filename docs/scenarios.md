# 赛题编写与导入

赛题 bundle 是一个目录：`sysbox/` 描述可独立部署的拓扑，根目录的比赛元数据描述题面、flag 目标和服务检查。CyberField 发布不可变 revision；修改已发布内容应重新导入，不修改运行中的 revision。

```text
my-scenario/
  metadata.yaml
  canary.yaml
  sla.yaml
  sysbox/
    field.sysbox.hcl
    files/...
```

- `metadata.yaml`：`name`、`difficulty`、`description`、按披露档位区分的 `task_low`/`task_mid`/`task_high`。
- `canary.yaml`：`canary.flags[]` 的 `name`、目标 `node` 和分值 `value`。运行时按 assignment、generation 和 objective 派生 flag；bundle 不存明文答案。
- `sla.yaml`：可选的外部探测与节点内进程存活声明。服务、节点和端口必须与拓扑一致。
- `sysbox/`：标准 Sysbox project。敏感 flag 通过 `secret://input/<name>` 在运行时注入；`team_index` 用于派生隔离网段。不要把 flag 放进 HCL、文件、日志或版本库。

以 [L1 示例](../campaigns/scenarios/test-L1-struts2-rce/metadata.yaml) 的同目录文件为起点。贡献赛题时让 `sysbox/` 的节点、镜像、网络和健康检查能独立验证；`canary.flags[].node` 与 `sla.yaml` 的节点名必须实际存在。题面按披露档位给出选手可见信息，不写入内部 flag 或管理员凭据。引用的 OCI/VM 制品必须能在目标宿主取得；拓扑描述不等于镜像分发。bundle 不接受指向目录外的符号链接。

先检查文件，再导入不可变 revision：

```sh
./cyberfield scenario templates
./cyberfield scenario import --dir ./my-scenario --dry-run
./cyberfield scenario import --dir ./my-scenario
./cyberfield scenario import --all --dry-run
```

`--dry-run` 只检查 bundle 并预览文件数，不调用 API；批量导入先校验全部目录，相同内容重跑幂等。也可在管理员赛题页上传 bundle。发布 revision 不创建比赛环境；[Campaign YAML](competition.md) 使用内置短名，管理员开赛后才为 active assignment 创建环境。提交贡献前验证导入、实际运行时的 flag 注入、服务健康和归档清理；只通过文件格式检查不能证明镜像或 VM 可启动。
