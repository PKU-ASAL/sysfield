# 比赛前端基础组件

此目录由比赛平台直接维护；业务组件位于上一级，业务页面位于 `features/`。
通过 `@/components/ui/button` 等本地别名导入。保留既有组件 API、Base UI 组合方式和主题行为，不依赖公共网站源码或发布包。

来源：从既有 `@sysfield/ui` 0.1.0 提取比赛实际使用的组件及传递依赖，源提交 `718c88891c1d7a8a99ec022813fe8a91f05695e4`。组件沿用 shadcn/Base UI、Recharts 等现有实现与依赖，保留源码内的署名说明；本次迁移不变更第三方许可。未引用的 breadcrumb 不迁入。

主题与字体在 `../../styles/tokens.css`，样式入口在 `../../index.css`。公共站的品牌 tokens 不属于比赛主题。
