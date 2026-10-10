# 实例状态迁移与恢复

适用于 Compose 单实例/专属 Sysbox 部署。工具不停止或启动服务，不删除源数据。复制和备份前，所有非数据库服务必须明确停止；running、restarting、paused 均不能视为离线。

## 发布与镜像

Gitea 是开发仓库。跨宿主发布时记录已审查源码、镜像 ID 与 registry `@sha256:` digest；本机 image ID 不能冒充 registry digest。`CYBERFIELD_IMAGE`、`CYBERFIELD_WEB_IMAGE`、`SYSBOX_IMAGE` 与 `CYBERFIELD_TETRAGON_IMAGE` 应来自同一验收组合，Sysbox API/agent 使用同一镜像。不要靠重标 `latest` 改变已验收版本。

在隔离实例完成相关 E2E 后，清点实际挂载和未完成 journal，执行下述离线备份并验证。切换时先启动兼容 Sysbox API/agent、核验能力，再启动 CyberField 与 Web。检查 `/ready`、运行指标、归档捕获和消费者状态；用专门比赛验证 ready、provision、观测、归档及权威清理。容器启动不等于发布完成。发生中断时保留 journal/lease，使用相同兼容 release 与更少 worker 恢复，不能删除迁移或操作行强行回退。[历史发布记录](../acceptance/registry-release-history.md)保留当时镜像与验收证据。

## 清点与预检

保留原环境文件及实际挂载清单。准备另一份受保护的目标环境文件，保持 project、主密钥、WG 私钥、数据库身份和卷名，只显式设置新的绝对数据根。不要覆盖正在使用的旧配置。

```sh
./cyberfield state preflight --project cyberfield --env-file /etc/cyberfield/next.env --source /absolute/old/sysbox-home
```

报告只含路径、文件数和容量。旧相对 `../.cyberfield` 必须先按原 Compose 基准解释为绝对路径。目标必须不存在，不能覆盖或合并不明目录；外部/绝对链接、设备/socket 等特殊文件要单独处理。

工具复制的是 **Sysbox home**。旧观测目录和 cache 分别清点；唯一制品副本必须保留。Docker 镜像、netns 和场景容器不是 home 的子文件，复制目录不等于迁移所有运行资源。

## 维护窗口复制

使用旧配置停止应用、Sysbox API/agent、观测等非数据库服务，并确认外部写入已停止。工具检查部署容器实际挂载，源必须对应所选实例 Sysbox home。

```sh
./cyberfield state copy --project cyberfield --env-file /etc/cyberfield/next.env --source /absolute/old/sysbox-home
```

复制到新 data_root/sysbox，保留权限、属主、内部相对链接并逐文件校验，成功后写权限 0600 的 migration.json。权限/容量不足会失败；源不变，失败暂存目录保留供检查。不得手工把标记改成 copied。

另将原 campaigns/ 复制到新根同名路径并核对内容权限；cache 只有在证明可重建时才可省略。不要借迁移重排 observations 归档。用目标配置 config-check，核对 mount source、原卷名，再启动验证身份、记录、环境查询和接入恢复。新位置接受写入后不能直接回切旧副本。

## 维护窗口备份

`make backup-db` 仍只备份平台数据库。平台/Sysbox 恢复包使用：

```sh
./cyberfield state backup --project cyberfield --env-file /etc/cyberfield/current.env --destination /backup/cyberfield/run-20260930
./cyberfield state verify --source /backup/cyberfield/run-20260930
```

目标必须是数据根以外的新目录。两个数据库运行，其余服务停止。缺少必要的 Sysbox home、控制面容器或服务身份时拒绝成功。

工具同时核对实际容器中的数据库配置。外部或共享 Sysbox 数据库、与本项目 PostgreSQL 不匹配的账户/库/端口均拒绝自动备份和复制；必须使用该外部数据库的专门恢复流程，不能导出本地空库代替。

包包含两个数据库的自定义格式 dump、Sysbox home tar、存在的 campaigns tar、服务身份、环境文件、实际容器配置及 SHA-256 清单。**其中包含密钥和凭据，必须作为秘密保管**：目录 0700、敏感文件 0600，生产转存受控独立介质。私有容器配置不打印到终端。

服务身份包括 sampler 和已配置的 observation writer，分别保存于 service-tokens 与 observation-identity。旧部署未配置后者时，manifest 显式记录 observation_identity_present=false，仍可先备份再升级。

这是停止写入期间的备份，不是自动热备。缓存、镜像、容器内存、Loki/Prometheus/Grafana 卷不在包内；遥测长期保存、Grafana 用户修改和唯一赛题制品要另行备份。失败备份不能作为恢复点。

## 恢复演练

恢复在独立受控宿主执行，不能让克隆租约连接生产数据面。

1. 执行 state verify；校验通过只说明已列文件未损坏，不代表恢复成功。
2. 建立匹配版本的两个空 PostgreSQL，分别用 `pg_restore --exit-on-error` 导入 postgres.dump、sysbox-postgres.dump；连接目标必须是演练环境。
3. 检查 tar 清单，将 home、campaigns 恢复到新目录并保留数字 UID/GID；不向现有未知实例解包。
4. 将 service-tokens 和已配置的 observation-identity 恢复到各自专属卷，保留控制面 UID/GID 与权限；核对备份私有配置中的主密钥、WG 固定身份及环境参数，不直接启动旧配置的生产端点。
5. 先验证成绩、身份、记录与 workspace 关联，再验证专属 Sysbox 和接入；元数据恢复不等于容器内存恢复。
6. 记录版本、命令、恢复时间、通过项、缺口和清理结果。

如果目标 Loki 为空，在停止恢复副本 obs 的情况下，同时删除恢复副本 `observation-consumers/loki` 和归档旁历史 `events*.jsonl.loki-offset`；保留 JSONL、manifest 以及两处 `.loki-time`，让 worker 从空游标重建历史。原生产实例不可直接执行此操作。继续使用原 Loki 时不要清除确认进度。数据库引用会周期性幂等重登记，无须手工写表。

历史隔离实例恢复演练见 [2026-10-02 验收](../acceptance/2026-10-02-replay-recovery-acceptance.md)。每次新部署仍需独立验证自身数据。

### 持久进程观测状态

启用持久消费者的部署还将 `cyberfield-process-state` 卷备份到
`process-exporter-state/`。备份根据已部署 exporter 的配置与卷挂载识别它；旧版本
没有配置该状态时不要求出现新卷，manifest 记录 `process_exporter_state_present=false`。
配置存在但卷缺失会拒绝备份，避免生成看似完整的恢复包。

恢复必须在新实例保持 collector/exporter 停止时完成：先恢复 campaigns 归档（包括
manifest、JSONL、Loki 进度），再将 `process-exporter-state/` 的全部内容复制到新实例
`cyberfield-process-state` 卷的 `/var/lib/process-exporter/`，保留权限。状态快照和归档
必须来自同一次离线备份；不得单独恢复较新的游标或丢弃快照中的存活集合。旧备份
没有快照时，新 exporter 从已提交的有序归档重新构建；随机命名历史段无法用于
可靠的存活重建，需重新创建赛题环境采集起始事件。
