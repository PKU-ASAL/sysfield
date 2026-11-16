# Objective 扣减接口扩展

状态：实施中；分支 feat/objective-score-adjustments，基线 19fec958。PR 未创建。

目标：保留环境默认比例，新增 objective 独立比例及版本；显式 0 免扣，use_environment_default=true 恢复默认并保留版本历史。只扩展现有 POST 与 snapshot，不增加第二套计分入口。

实现与验证顺序：

- [ ] 真实 PostgreSQL 回归：两个 100 分目标，默认 10%、第二目标 20% 得 170；先证明旧接口拒绝 objective_key。
- [ ] 追加 036 迁移：指令唯一键增加 objective_key，新增 (progress_root, objective_key) 状态，保存接收/应用比例、版本及继承标记。
- [ ] 接收沿用身份、归属、代次与截止复核；目标必须存在于 assignment 的 canary_variable。旧请求摘要编码保持不变，独立版本以目标行锁串行。恢复默认要求 objective 且不携带比例。
- [ ] worker 在同一环境事务中读取覆盖并原子发布结果；dirty 驱动 objective-only 更新，每笔奖励输出实际比例与来源；snapshot 返回未获奖 objective 的状态且保持选手目标隐藏规则。
- [ ] HTTP/OpenAPI 与消费者测试覆盖新字段、缺失比例、恢复默认、未知 objective；数据库测试覆盖幂等、并发、先比例后奖励、重置、restore/fresh、撤销与跨场拒绝。
- [ ] 聚焦测试后运行数据库与 race、Go 全套、构建/静态检查、相关浏览器测试；独立代码审查后修正。
- [ ] 更新计分、运维、CHANGELOG 与本地赛事章程；完成后删除本任务及索引项。

接口：objective_key 可选；use_environment_default 可选、仅 true 时表示恢复默认；普通设置必须提供整数 deduction_basis_points。Receipt 的版本属于请求 scope；环境默认版本不因 objective 写入变化。snapshot 的 objective_adjustments 显示各 scope 接收/应用状态，award 显示 applied_basis_points 和 deduction_source。
