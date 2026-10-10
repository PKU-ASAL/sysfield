# 蓝队观测授权阶段

`observations:read` 与 `observations:export` 是蓝席位能力。网关每次请求从定稿 Match
读取蓝队身份，固定 generation 游标并重新鉴权。红席位的攻击/flag scope 不包含观测；
蓝席位凭据只允许观测导出，不允许 flag 提交、环境切换、管理接口或攻击 package。

计分、进度和 verify-flag 使用定稿红席位，蓝队不能通过旧环境命名 team 或提交 flag
改变收分队伍。缺失定稿席位时拒绝请求，不从旧 assignment.team_id 推断。

本阶段只接通授权边界，未开放共享模式创建、蓝队防守命令或红蓝完整E2E。真实蓝队
查询与导出应在历史代次目录完成后，在隔离 Docker/VM 环境进行联合验收。
