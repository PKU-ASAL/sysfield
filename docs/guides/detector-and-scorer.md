---
title: 检测与评分服务
description: 为一场比赛签发服务凭据，启动并发布检测与评分，以及 B 榜的分析服务操作。
---

# 检测与评分服务

检测服务的机制见[检测服务](../concepts/detection.md)，扣分规则见[蓝队扣分契约](../reference/blue-team-penalty-contract.md)，容器部署见[检测 Docker 部署](../../deploy/detector/README.md)。

## 用命令行签发检测与评分凭据

`./sysfield detector up <比赛 ID> --admin <管理员>` 会自动完成下面的签发；只有单独签发或轮换凭据时才需要手工运行。

检测服务（`detector`）和评分服务（`scorer`）的凭据可以不经过管理页，由控制节点上的一次性容器签发，令牌只写进文件，不打印、不经过命令行参数。身份和权限由 profile 固定，不能自己填：

| profile | 服务身份 | 权限 |
| --- | --- | --- |
| `detector` | `detector` | `analysis:observations:read` |
| `scorer` | `scorer` | `scoring:read`、`scoring:adjustment:write` |

```sh
docker compose --project-name <project> --env-file <env 文件> -f deploy/compose.yaml \
  run --rm --no-deps -v /etc/sysfield/detector:/out api \
  issue-service-credential --campaign <比赛 ID> --profile scorer \
  --admin <管理员邮箱或用户 ID> --out /out/scorer-platform-token
```

- 容器内用户是 `app`（UID/GID 10001），写出的文件为 0640，属主 10001:10001，与检测服务容器的缺省用户一致，目录需要允许该用户写入。
- `--admin` 必须是一位**已批准的管理员**：凭据按这位管理员的名义签发，规则与管理页相同，管理员被停用或撤权，凭据随之失效。命令不会创造新的签发者。
- 有效期 `--days` 1 到 30，缺省 30；凭据只绑定 `--campaign` 这一场。
- 幂等：`--out` 已存在且里面是这场比赛、这个 profile 的有效凭据时什么也不做；里面是别的内容时报错且不覆盖，需要先移走。
- 目的文件在签发前先创建；如果写出失败，刚签发的凭据会被立刻吊销，不会留下无人持有的令牌。
- 其他一次性运维子命令（如 `local-admin-reset`）用同样方式运行：同一个镜像、`run --rm --no-deps api <子命令>`。

## 分析服务与 B 榜

管理员在“服务凭据”选择比赛后签发只读分析、B 榜发布或明确的组合权限；全局凭据仅由超级管理员管理。凭据只显示一次；轮换先签发并部署新凭据，再撤销旧凭据。比赛只读分析包含本场保留的历史、退休和 admin-only 遥测，不改变普通蓝队权限。

启用 B 榜时，在比赛成绩页配置稳定的发布服务身份和接收截止时间（不得早于比赛结束）。外部发布方读取目录与证据，计算环境默认或指定 objective 的最终比例后 POST 指令；平台不计算告警数量或阈值。规则：

- 请求必须携带 `deduction_basis_points`，即使比例为 0；
- 省略 `objective_key` 设置环境默认比例；提供它设置单目标覆盖；
- `use_environment_default=true` 且比例为 0 时，该 objective 恢复继承环境默认值；
- 环境和每个 objective 的版本分别递增；重试使用同一个 `request_id` 和 payload；
- 多个检测器在外部合并，由一个权威发布方发送最终比例。

迁移 035 创建 B 配置、指令历史及派生结果，036 增加 objective 比例和独立版本；按正常备份/升级流程执行，不改历史迁移。当前只完成本地数据库、接口与浏览器验证；真实分析模块、生产吞吐和实机数据链路仍需独立验收。
