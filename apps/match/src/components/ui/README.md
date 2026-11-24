# 比赛前端基础组件

此目录由比赛平台直接维护；业务组件位于上一级，业务页面位于 `features/`。
通过 `@/components/ui/button` 等本地别名导入。保留既有组件 API、Base UI 组合方式和主题行为，不依赖公共网站源码或发布包。

来源：从既有 `@sysfield/ui` 0.1.0 提取比赛实际使用的组件及传递依赖，源提交 `718c88891c1d7a8a99ec022813fe8a91f05695e4`。组件沿用 shadcn/Base UI、Recharts 等现有实现与依赖，保留源码内的署名说明；本次迁移不变更第三方许可。未引用的 breadcrumb 不迁入。

主题与字体在 `../../styles/tokens.css`，样式入口在 `../../index.css`。公共站的品牌 tokens 不属于比赛主题。

## 版式约定（token 与选用规则）

颜色、圆角、字体、版式尺寸都来自 `../../styles/tokens.css`。页面和业务组件只引用 token 或下面的选用规则，不写裸数字（`w-[36rem]`、`text-[10px]` 之类）；缺一个尺寸时先补 token。

| 场景 | 用什么 |
| --- | --- |
| 表格 | 一律 `components/data-table.tsx` 的 `DataTable`，不要直接用 `ui/Table` 或手写 `<table>`。表头高 `--table-head-h`，数据行 `--table-row-h`，单元格水平内边距 `--table-cell-px`，页内最大高度 `--table-max-h` |
| 分页 | 客户端分页由 `DataTable` 自带；服务端游标分页用 `CursorPagination`。外观和文案相同：“上一页 / 下一页”，按钮 `size="sm"` |
| 趋势图 | `ScoreTrend`，绘图区高度 `--chart-h`；图例在绘图区之外 |
| 页面区块间距 | `gap-section`（`--section-gap`）；卡片之间、卡片内区块 `gap-card`（`--card-gap`）；工具栏里的控件 `gap-2` |
| 圆角 | 卡片、面板、对话框 `rounded-lg`；输入、按钮、徽标 `rounded-md`；不单独写裸 `rounded` |
| 按钮 | 页面和表格工具栏用 `size="sm"`；仅图标用 `icon-sm`；`lg` 只用于登录和主操作入口；同一行里不混用尺寸 |
| 选手端内容宽度 | `max-w-content`（`--content-max-w`） |

选手端和管理端共用同一个业务组件时，差异用明确命名的能力开关（如 `interactive`）表达，不用一个布尔值同时决定布局和功能。
