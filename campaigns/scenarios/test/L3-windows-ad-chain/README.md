# Windows AD S3-1 Three-Host Deploy Chain

这是现有 S3-1 两主机链的三主机扩展：

`OPS01 → APP01:8080 部署备份 → svc_deploy → DC01 S3-Readers → DC01 S3Flag`

OPS01 是攻击起点，APP01 只在隔离队伍网段的 TCP 8080 暴露部署备份；该备份泄露可修改域组成员的 `svc_deploy` 凭据。参赛者需要通过 LDAP 将该服务账号加入 DC01 的 `S3-Readers` 组，再从 DC01 的 `S3Flag` SMB 共享读取目标文件。OPS01 的 `OpsDrop` 是辅助投递共享，不属于最终拿 flag 的必经步骤。三台主机都使用现有已校验的 Windows Server 2025 qcow2 基线，固定在同一 `/24` 隔离网络内，并逐台启用 ETW collector。ETW 当前仅在 guest 内离线收集，尚未接入 sysfield 规范观测归档或蓝队观测工作区。

APP01 的配置备份通过 HTTP 提供，因为当前 Windows Server 基线下成员机之间的 SMB 登录不稳定。主攻击链保留到 DC01 的 SMB 访问，用它验证 AD 组权限变化是否实际授权读取目标共享。

两个 Windows Server 2025 基线是节点上的外部制品，HCL 固定了它们的 SHA-256；导入赛题 bundle 不会上传镜像文件。

初始化检查从不重启的 DC01 轮询 APP HTTP 与 OPS SMB 端点，避免域加入重启打断检查；这不代替 OPS→APP 的真实攻击链验收。

## Guest collector installation (migration note)

Sysbox removed the `windows_etw` provider option and no longer reports an
`observation_source` field; this scenario no longer opts in. If the scenario
needs the standalone Windows ETW collector, ship its artifacts inside the
bundle (for example `files/collector/`) and install them with node
`provisioner "file"` / `provisioner "exec"` blocks. File sources resolve
relative to the bundle root, and the steps run on create and after every reset.

The exact blocks, and how to test the result (apply, verify the collector
service or ETW session with a root check, reset and verify again, confirm
`/v1/topologies/{name}/nodes` has no `observation_source`), are in
[`docs/guides/scenarios.md`](../../../../docs/guides/scenarios.md) under "Guest 采集器安装".
