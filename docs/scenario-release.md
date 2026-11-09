# 赛题发布顺序与解锁

本文说明代码行为，不表示某个实例已部署。上线步骤见[运维](operations.md)；不要在仍有比赛运行时为了启用本功能重启服务或执行迁移。

## 使用方式

- **建赛**：选择赛题后，在“发布顺序与前置条件”中上下调整顺序，为每题选择模式与前置题。建赛一次提交完整规则，不存在先开赛再补规则的窗口。
- **开赛前**：比赛的赛题页可编辑全部当前赛题的顺序、前置关系和模式，即使已创建 Match，也不会改写历史环境归属及其 ordinal。
- **比赛中**：在赛题页勾选一道或多道题，填写原因，选择“统一开放”“统一关闭”或“按前置条件开放”。变更影响该比赛所有对应环境及之后加入的队伍。开赛后不允许重排现有名单或改写其依赖图；导入新题时可以为新题配置规则。
- **参赛者**：锁定题显示原因和未满足的前置题，不加载题面、接入或 Agent 凭证控件；提交 flag 后刷新解锁结果。开放只是允许访问，由选手自行切换，仍受并行环境上限约束。

### 三种模式

| 值 | 含义 |
| --- | --- |
| `auto` | 同一 Match 的所有前置题均完成后开放；无前置题时开放 |
| `force_open` | 忽略前置完成情况，统一允许访问 |
| `force_closed` | 无论是否完成前置题，统一禁止访问 |

展示顺序不是依赖关系，移动题目不会隐式创建 A → B 关系。切回 `auto` 后，不满足前置条件的 Match 会重新锁定。`force_open` 不绕过账号/席位、比赛生命周期、环境归档、单环境管理员暂停或运行资源清理约束。

## “完成”的精确定义

依赖属于比赛内不可变 `revision_id`，不是同名题目或全平台目录。对当前题所属的 **同一 Match**，读取各前置题的当前 Assignment；该 Assignment 当前 `progress_root` 中，声明的每个 flag objective 均已有 `score_awards(kind='flag')`，才算完成。

- 多前置题为 AND，零分 objective 也必须提交；不以总分、全场首解或其他队伍完成情况替代。
- Offensive 按该队 Match；Adversarial 按固定红蓝配对 Match 的红席成绩。另一 Match 的解题不传播。
- 重置 generation 不清除同一进度谱系的完成情况；隐藏计分不撤销完成事实。已完成的前置题之后被统一关闭，也不抹掉事实。
- 无 flag 的题不能作为自动前置题；拒绝循环、自依赖、重复或跨比赛依赖。
- 每个 Match 必须分配当前题的全部前置题。仍被当前题依赖的前置题，不能移除、单独归档或 `fresh` 重开；先处理后继题。`restore` 沿用既有进度语义。

## 关闭并不是删除

关闭操作在一个事务内保存规则、递增版本、记录操作者/原因和幂等结果，并对将变为锁定的 Assignment：

1. 禁用 active，登记现有 `suspend_pending`/intent revision；不删除 Match 当前映射，不改成绩或 generation。
2. 撤销 access leases 和 API credentials，删除已准备的接入包。
3. 拒绝尚未审批的 reset；若已有 `pending/running/rebuilding` reset，则**整批拒绝**并返回 blockers，不进行部分关闭。
4. 由既有协调器、reconcile/journal、WireGuard 撤销流程异步完成实际停止，不引入第二条资源执行路径。

HTTP `202` 表示事务已受理，不等于网络 peer 和容器已清理完成。管理员面板通过 `suspend_pending` / `release.closing` 显示收敛状态；已有连接可能持续到既有撤销/清理循环完成。API/网关在下一次请求即检查发布策略。不能收回用户此前已下载的题面或复制到本地的信息。

再次开放不会自动激活环境、恢复旧凭证或复活旧接入包。单环境 `admin_paused` 保持独立，需按原流程恢复。快速切换仍沿用已有 intent/journal 语义，资源不能越过旧暂停清理屏障。

## API 与持久化

接口细节以 [OpenAPI](../services/match/api/sysfield.v1.yaml) 为准：

- `PUT /v1/campaigns/{campaign_id}/scenario-release-rules`：开赛前完整替换当前名单的顺序和规则，不增删赛题。
- `POST /v1/campaigns/{campaign_id}/scenario-release`：批量变更 mode。
- `GET /v1/contestant/assignments/{assignment_id}/scenario`：按当前席位和解锁状态读取题面；旧 revision 读取接口也执行发布检查。

两个写接口要求管理员浏览器会话、`expected_version`、`idempotency_key` 和非空 `reason`。相同请求重试返回原结果；同 key 不同请求或旧版本返回 409。需要刷新后重新确认的冲突不能当作成功。

数据库迁移 `028_scenario_release.sql` 增加 roster 的 `release_mode` 和有复合外键的依赖表，扩展现有操作流水。默认 `auto`、无依赖，因此原比赛默认行为不变。依赖外键指向保留的 `campaign_scenarios`，不指向可删除的全局 `scenarios`。归档导出包含规则、依赖和发布操作。

可用性按需批量计算，不保存易失真的 unlocked 布尔值。激活、评分、接入包、租约、凭证、reset 和后台 apply admission 均在自身边界检查；观测读取/导出经 API 和 gateway 检查，管理员历史查阅不受参赛者锁定限制。

## CLI 定义

`scenarios` 的顺序决定初始展示顺序；YAML 里的短名在发布后转换为不可变 revision：

```yaml
scenarios:
  - L1-struts2
  - L2-struts2-records
release_rules:
  L1-struts2:
    mode: auto
  L2-struts2-records:
    mode: auto
    prerequisites: [L1-struts2]
```

未配置规则时兼容原行为。全体题均锁定且无 active 环境时，`campaign up` 显示“等待管理员发布赛题”，而不是等待 ready 超时。它不会因解锁自动增加运行环境。

## 比赛结束后的验证与上线检查

1. 先在隔离实例备份、还原数据并试迁移；应用、gateway、前端作为同一版本验证，不能只替换 UI。
2. `028` 会修复旧版“暂停误删当前映射”造成的**唯一且未退休**的环境映射。若同一 Match/revision 存在多个非退休历史环境，迁移会拒绝并要求人工核对，不会猜测应保留哪一个。
3. 验证 A+B → C：另一队不能共享解锁，零分 flag 也参与判定；验证全锁仍可登录、新加入队伍继承规则。
4. 激活 C 后统一关闭：检查新请求拒绝、凭证失效、接入包撤销、peer 注销、容器停止，成绩和观测保留；重新开放后必须重新切换/领取接入。
5. 验证 reset 阻塞导致整批回滚、冲突和重试、进程重启后的清理恢复，以及只读蓝席/观察者和旧接口不能绕过。
6. 真正的 Sysbox/WireGuard、Docker、Linux 挂载和在线迁移测试必须在隔离宿主进行，不能用现有比赛充当测试环境。

真实数据面验收入口：`make test SUITE=e2e-scenario-release E2E_RESOURCE_WORKERS=2`。需要显式的已验证 `SYSBOX_IMAGE`，并仅能在空闲隔离宿主串行运行；范围和前提见 [E2E 指南](../tests/e2e/README.md)。
