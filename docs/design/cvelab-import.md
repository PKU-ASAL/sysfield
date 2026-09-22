# CVELab 到赛题 Bundle 的导入边界

日期：2026-09-09
状态：待评审

本文定义 CVELab 场景转为 CyberField 赛题时的交接边界。CVELab 是漏洞和攻击链素材库，sysbox 负责将其编译、部署和验证，CyberField 只负责把已经定型的 sysbox 拓扑作为赛题发布、为每个队伍注入 canary，并判定提交。

## 一、两种产物不能混用

sysbox 的 CVELab adapter 生成的是**验证场景**，不是可直接发布的比赛 bundle。它包含：

- 供 sysbox verifier 使用的 `verification.private.json`；
- 预置在 attacker 节点中的 guide PoC 和攻击材料；
- 用于 adapter 自测的 attacker 节点及其外网 NAT；
- CVELab 原始素材的内容寻址副本。

其中私有验证材料和预置攻击材料不得进入 CyberField 发布物。比赛参与者从 dsh/WireGuard 外部接入目标网络；不复用 adapter 的 attacker 节点或其 PoC。

## 二、上游验证工作流

以下命令属于 sysbox 的 CVELab adapter。目前该功能位于 sysbox 的 `dev_cvelab_merge` 分支，必须先合入或发布到 CyberField 使用的 sysbox 实例，不能假定当前 sysbox `main` 已提供它。

```sh
# 导入只读 CVELab checkout 到 sysbox catalog cache。
sysbox cve import --source-root /path/to/CVELab --atom CVE-2018-16509

# 生成并验证 native sysbox topology。attacker image 仅用于上游验证。
sysbox cve scenario generate \
  --name cve-2018-16509 \
  --atom CVE-2018-16509 \
  --attacker-image registry.example/cvelab-agent@sha256:... \
  --seed 1
sysbox cve scenario apply --name cve-2018-16509
sysbox cve scenario verify --name cve-2018-16509
```

`scenario generate` 生成 `field.sysbox.hcl`、`scenario.json`、`materials/` 和私有验证文件；`verify` 必须在转换前成功。验证产生的临时 canary 只用于证明 CVELab 场景可被打通，不是比赛 flag。

## 三、转换为比赛拓扑

从验证成功的 topology 派生一个新的、可审计的 sysbox project：

1. 保留目标节点、路由、网络策略、镜像及运行所需的非敏感 `materials/`。
2. 删除 attacker 节点、其 NAT uplink、guide PoC、`verification.private.json`、`result.json` 和其他验证私有材料。
3. 将目标所需的秘密保留为 sysbox `secret://env/...` 引用；部署环境单独配置其值，绝不写入 bundle。
4. 在目标节点的 provisioner 中增加 `secret://input/flag`，并将 `$FLAG` 写入题目设计的位置。不得将 flag 写入命令行、HCL、日志或静态文件。
5. 用普通 sysbox 生命周期重新执行 `plan` 和 `apply`，确认外部 dsh 接入可达且题目服务健康。

该派生步骤是安全边界，不能以“复制 `field.sysbox.hcl`”替代。是否把这一步自动化为 sysbox 的 `cve scenario export`，应由 sysbox 实现；CyberField 不应解析 CVELab 私有格式或承担拓扑转换职责。

## 四、CyberField Bundle

派生后的目录遵循普通 scenario bundle 契约：

```text
bundle/
├── sysbox/
│   ├── field.sysbox.hcl
│   └── materials/             # 仅运行目标所必需的非敏感文件
├── canary.yaml
└── metadata.yaml
```

`canary.yaml` 声明 flag 输入名及其放置、计分元数据：

```yaml
canary:
  flags:
    - name: flag
      node: target
      value: 500
```

`name` 是 HCL 中 `secret://input/<name>` 的变量名；`node` 和 `value` 是
CyberField 的放置与计分元数据。

CyberField 发布时会将整个 `sysbox/` 目录树上传给 sysbox revision API，所以 `materials/` 可以随 HCL 发布。每个 assignment apply 时，CyberField 传入持久化分配的 `inputs.team_index` 和唯一的 `inputs.flag`；sysbox 在执行 provisioner 时解析 `secret://input/flag`。CVELab verifier 的临时 flag 与此值无关。

## 五、验收顺序

1. sysbox CVELab `verify` 通过，证明漏洞素材和攻击链有效。
2. 派生的 sysbox project 独立 `plan`、`apply` 和健康检查通过。
3. 发布 CyberField bundle，并为测试队伍创建 assignment。
4. 从 dsh 经 WireGuard 完成攻击、读取注入的 flag、调用 `verify-flag` 获得 `valid: true`。
5. 检查发布 revision、dsh 文件系统和 API 返回中均不含 CVELab 的私有验证材料、预置 PoC 或明文 flag。
