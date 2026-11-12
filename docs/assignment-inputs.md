# 绑定 Assignment 的私有输入

最新 Sysbox host-supervisor 使用固定环境，旧 Agent 的自定义环境变量不应作为凭据通道。常规业务可将 HCL 引用改为 `secret://input/<name>`，由管理员在私有部署环境设置 `SYSFIELD_RUNTIME_INPUTS_JSON`：对象键为 assignment ID，值为 `{ "revision": "<完整 Sysbox sha256 revision>", "inputs": { "<名称>": "<私有值>" } }`。先发布、创建 assignment，再配置凭据，最后显式开场；明文不进入场景包或应用数据库。

绑定仅适用于指定 assignment 和不可变 revision；不能覆盖 `team_index` 或现有 flag 输入。首次准入与历史代际重放使用同一来源，全部值计入原有输入摘要。已接受操作未结束前移除或更换值会被摘要检查拒绝，不能用配置变更重放另一份秘密。配置错误不回显输入值。该入口是受信任部署配置，不是参赛者 API，也不向新场景自动授予旧凭据。
