# 镜像发布与升级

Gitea 是开发仓库；需要跨宿主部署时，将已审查的提交发布到选定 registry，并用完整 `@sha256:` manifest digest 固定镜像。不要把本机 image ID 当作 registry digest，也不要靠重标 `latest` 改变已验收版本。历史发布结果与 digest 证据见[发布记录](../acceptance/registry-release-history.md)。

一次发布必须成套核对：

- `CYBERFIELD_IMAGE`：控制面、网关与 exporter 使用同一后端 release。
- `CYBERFIELD_WEB_IMAGE`：与该后端契约匹配的前端资源。
- `SYSBOX_IMAGE`：API 与 agent 必须使用同一经过能力验收的镜像。
- `CYBERFIELD_TETRAGON_IMAGE`：固定上游和源构建摘要的传感器镜像。

发布顺序：在隔离实例完成相关 E2E；记录源码提交、镜像 ID 与 registry digest；离线备份并验证两个数据库与归档；确认没有不明 journal ownership；先更新 Sysbox API/agent 并核验能力，再更新 CyberField 和 Web；检查 `/ready`、运行指标、归档捕获和消费者状态；用专门比赛完成 ready、provision、观测、归档及权威清理核对。不要仅因 Compose 容器启动就宣称发布成功。

历史迁移只追加。发生中断时使用相同兼容 release 和更少 worker 恢复，保留 journal 与 lease；旧二进制不能通过删除迁移或操作行来强行回退。完整恢复步骤见[资源执行](../../operations.md)与[状态备份](../../operations.md)。

备份包含私有配置与身份，目录限制为 0700、敏感文件 0600；不上传 Git 或公开 release。恢复演练在独立实例验证 schema、成绩、身份、归档与运行资源，不覆盖生产数据，也不把 `pg_restore --list` 当成恢复完成。
