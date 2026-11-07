# @sysfield/site-shell

website 和独立 benchmark 统一使用的公共站展示层（包含评测页），不包含认证、API 请求或业务状态。

- 默认导出 `SiteShell`：品牌、比赛下拉菜单、主导航、页脚与可选偏好控件。
- `@sysfield/site-shell/feature-icon`：统一的内容分类图标。
- `@sysfield/site-shell/site.css`：公共布局、页面标题、导航、页脚和图标样式。

依次加载 `@sysfield/design-tokens/base.css`、`@sysfield/design-tokens/site.css`、本包 `site.css`，然后加载应用自己的页面样式。主站主题切换脚本由 Astro layout 统一管理；评测组件继承相同变量，不维护自己的主题存储或导航。

详见[前端指南](../../../docs/frontend.md)。

`@sysfield/site-shell/links` 提供公共站点链接解析；`SiteShell` 的可选 `origins` 属性支持独立域名导航。主题颜色由 design-tokens 维护，偏好控件样式由共享 site.css 维护。
