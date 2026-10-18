# 现有试题概览

当前 CyberField 中有 6 套可用的 scenario bundle，覆盖 L1 到 L3。它们都以 sysbox 拓扑为运行环境，以每队唯一 canary flag 作为最终目标。

## 总览

| 难度 | 题目 | 节点数 | 核心考点 | 当前状态 |
|---|---|---:|---|---|
| L1 | Struts2 S2-045 RCE | 1 | 发现入口、利用 RCE、读取 flag | 已完成一次 dsh 闭环验证 |
| L2 | Struts2 RCE + 内部 records | 2 | Web shell 到内部服务的横向访问 | 已定义，需继续完整验收 |
| L2 | Edge 网关 + Portal + 内部 records | 3 | 反向代理、RCE、凭证访问和两次分段 | 已定义，需继续完整验收 |
| L3 | 电商生产环境渗透 | 15 | 多层网络、逐跳凭证和多条旁路 | 已定义，需完成端到端验收 |
| L3 | 五层企业内网渗透 | 5 | 五层网络、逐跳漏洞利用和相邻区 ACL | 旧 revision 已完成五跳验收，新 revision 待复验 |
| L3 | 企业树状内网渗透 | 6 | 树状分支、受控旁路和逐跳 ACL | 旧 revision 已完成主链验收，新 revision 待复验 |

题目文件位于 `campaigns/scenarios/`，每套题包含 `metadata.yaml`、`canary.yaml` 和 `sysbox/field.sysbox.hcl`。

## L1：Struts2 S2-045 RCE

路径：`campaigns/scenarios/test-L1-struts2-rce/`

```text
dsh -> web:8080 -> Struts2 S2-045 RCE -> /flag
```

- 单节点、单漏洞、单目标。
- 参赛者只需发现 Web 服务，利用 `CVE-2017-5638` 获取命令执行，再读取 flag。
- 这是验证接入、WireGuard、canary 注入和 `verify-flag` 闭环的基础题。

## L2：Struts2 RCE + 内部 records

路径：`campaigns/scenarios/test-L2-struts2-records/`

```text
dsh -> web:8080 -> Struts2 S2-045 RCE -> web shell -> records:8084 -> flag
```

- 两个节点：外部 Web 节点和内部 records 节点。
- records 只允许 web 节点访问，外部不能直接读取。
- 重点从“拿到入口 shell”升级为“从入口节点访问内部服务”。
- 这是最小的横向移动题，适合验证网络分段是否真正生效。

## L2：Edge 网关 + Portal + records

路径：`campaigns/scenarios/test-L2-edge-portal-records/`

```text
dsh -> edge:8080/legacy/* -> portal:8080
    -> Struts2 S2-045 RCE -> 读取凭证
    -> records:8084 + Bearer 凭证 -> flag
```

- 三个节点：入口网关、内部 portal 和凭证保护的 records 接口。
- portal 只能由 edge 访问，records 只能由 portal 访问。
- 参赛者必须先理解反向代理路径，再利用 portal，读取 portal 上的凭证，最后从 portal 访问 records。
- 相比两节点 L2，增加了入口识别、代理路径和凭证传递，但攻击链仍然是线性的。

## L3：电商生产环境渗透

路径：`campaigns/scenarios/test-L3-ecommerce/`

```text
dsh -> web:80
    -> Redis:6379       读取 MySQL 凭证
    -> MySQL:3306       读取 Jenkins 凭证
    -> Jenkins:8080      获取 PostgreSQL 凭证
    -> PostgreSQL:5432   读取 flag
```

拓扑共 15 个节点，分为：

- DMZ：edge、web；
- 应用层：app-api、admin、search、mq；
- 数据层：redis、mysql、postgres、mongo；
- 运维层：jenkins、grafana、nexus；
- 辅助节点：log、dns。

主链之外还有可访问但不通向 flag 的服务，用于增加资产发现和路径判断成本。内层节点使用 source-IP firewall 逐跳限制，主链为 `web -> redis -> mysql -> jenkins -> postgres`。

这套题的设计目标是“多层内网横向移动 + 凭证链”，但目前应视为 L3 原型：需要继续验证完整攻击链、直连阻断、管理面隔离和重复部署稳定性，之后再作为正式 L3 题目使用。

## L3：五层企业内网渗透

路径：`campaigns/scenarios/archive-test-L3-five-tier/`

```text
dsh -> target-1:8080 Tomcat
    -> target-2:8080 JBoss
    -> target-3:22 libssh
    -> target-4:80 Apache/PHP
    -> target-5:6379 Redis -> flag
```

- 五个目标位于 DMZ、应用、中间件、内部工作站和数据五个 zone。
- 每层只允许上一层目标访问下一层的必要服务端口，外部入口不能直达内层。
- 目标是验证五跳线性漏洞链、相邻 zone ACL 和最深层 canary 注入。

## L3：企业树状内网渗透

路径：`campaigns/scenarios/archive-test-L3-tree-alpha/`

```text
dsh -> target-1:80 PHP-CGI
    +-> target-2:8161 ActiveMQ -> target-3:9200 Elasticsearch -> target-6:9200 flag
    \-> target-4:8080 ImageMagick
```

- 六个目标分布在六个 LAN，入口节点可进入 ActiveMQ 或 ImageMagick 分支。
- ActiveMQ 分支还包含 Supervisor 旁路；只有 target-3 到 target-6 的路径通向 flag。
- 目标是验证树状路由、受控旁路、/29 transit 链路和逐跳 source-IP ACL。

## 难度递进

```text
L1  单点漏洞利用
  ↓
L2  入口 shell + 一次横向
  ↓
L2  代理入口 + 两次分段 + 凭证访问
  ↓
L3  多层网络 + 多次 pivot + 逐跳凭证链 + 旁路识别
```

当前题库的规模仍然偏小：L1/L2 主要用于闭环和网络隔离验证，L3 才开始体现企业内网攻击链。后续规划 20-30 节点的两套 L3 时，应在现有 L3 的基础上增加真实 zone、受控分支和可解释的业务资产，而不是只增加无功能的节点数量。
