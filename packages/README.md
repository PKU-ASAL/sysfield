# 共享包

按领域组织，分组目录本身不是 workspace 包。应用只通过包名导入，不依赖物理目录。

| 目录 | 包名 | 职责 |
| --- | --- | --- |
| `ui/components` | `@sysfield/ui` | 基础 UI 原语 |
| `ui/design-tokens` | `@sysfield/design-tokens` | 字体、主题与品牌变量 |
| `ui/site-shell` | `@sysfield/site-shell` | 公共导航、页脚与展示组件 |
| `benchmark/view` | `@sysfield/benchmark-view` | 可嵌入的评测工作区 |
| `benchmark/schema` | `@sysfield/benchmark-schema` | 公开评测结果格式与校验 |

`pnpm-workspace.yaml` 显式匹配 `packages/ui/*` 和 `packages/benchmark/*`。新增包时保持依赖单向：benchmark 展示可以依赖 UI，UI 不能依赖 benchmark 或任何 app；schema 不依赖页面、会话或私有数据库。

页面样式留在应用，组件样式留在所属包。详见[前端指南](../docs/frontend.md)。
