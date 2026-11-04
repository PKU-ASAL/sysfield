# @sysfield/design-tokens

共享字体、主题和语义变量，不存放页面布局。

- `base.css`：Tailwind/shadcn 基础、Geist 字体与比赛 UI 的语义主题。
- `site.css`：`.portal` 作用域内的公共站品牌变量，米白底色与北大红强调色。

公共导航和页脚样式由 `@sysfield/site-shell/site.css` 管理；首页、项目、关于和赛事页面样式由 website 管理；`packages/benchmark-view` 管理评测工作区并继承主站主题。主站暗色变量覆盖位于 `apps/website/src/styles/appearance.css`，不会改变 match 主题。
