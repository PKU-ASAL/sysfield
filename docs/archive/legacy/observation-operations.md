# 观测查询与归档导出

两条读取路径都由网关按定稿蓝席、Assignment 和 generation 授权。Loki 流适合在线搜索；规范归档导出适合完整取证，独立于 Loki。红席不能通过任一路径读取观测。源端交付与丢失边界见[观测契约](../../architecture.md)。

## 在线查询

`GET /v1/assignments/{assignment_id}/observations/stream` 返回 Loki 的 `status`、`data.result` 和 `pagination`。网关由可信 Assignment 派生 topology，不接受调用者自选 LogQL 或文件路径。

- `start`、`end` 是 Unix 纳秒字符串，表示半开 `[start,end)`，窗口最长 24 小时；默认最近五分钟。
- 可选 `event_type`；`limit` 为 1–200，默认 100。
- 读取 `pagination.has_more`，为真时用不透明 `next_cursor` 请求同一路径和相同 `event_type`，省略 `start`、`end`、`limit`。即使数据页为空，也只在 `has_more=false` 时停止。
- 游标签名绑定 assignment、generation、topology、过滤器、limit 与原始终点；网关重启、分组内容改变或权限变化后从头遍历。查询是实时视图，不是固定快照；迟到事件需重新重叠查询。

单页最多 200 条；密集时间戳组使用稳定位置续传。单组超过 4999 条/16 MiB，或单条无法放入页面时显式返回 422，不静默跳过。调用端区分 400、401、403、409、422、502 与真正空结果。[历史分页证据](../evidence/2026-10-08-observation-stable-position.json)只对应当时的版本和负载。

## 规范归档导出

`GET /v1/assignments/{assignment_id}/observations/export` 读取已提交 manifest。首次请求固定 segment 序列、最终提交字节水位与元数据摘要；后续追加不进入该快照。续传签名绑定此前缀、segment 与字节偏移，每个 chunk 重新授权当前目标 generation。缺失、截断或不支持的归档显式报错，不能伪造空导出。

响应为 NDJSON：`type=event` 包含原始事件、`event_id`、`sequence`、`offset`；结尾 `type=checkpoint` 包含 `count`、`snapshot`、`complete`，未结束时还有 `next_cursor`。**完整收到 checkpoint 才确认当前 chunk**；只有 `complete=true` 表示整个快照完成。断线、EOF 或错误响应不能当成功；重试上一个已确认 cursor，未确认数据可能重传。

默认 chunk 目标约 8 MiB、最多 4096 条；大单条受归档记录上限约束。导出目录和网关归档挂载为只读，不接受任意路径。CLI 自动校验 checkpoint、记录数与快照身份，完成的 chunk 原子落盘：

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

输出父目录须预先存在；同一命令可续传已完成 chunk。网关重启使旧 cursor 失效时，用新的输出目录重新遍历。token 文件受保护，不在命令参数、日志或结果中打印原文。[历史导出证据](../evidence/2026-10-08-archive-export.json)保留当时的实机边界。
