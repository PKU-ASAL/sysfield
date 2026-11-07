# @sysfield/benchmark-view

可嵌入的公开评测工作区：Rank、Pareto、维度筛选、搜索与待发布状态。只负责组件，不提供文档外壳、路由、导航、页脚或主题偏好存储。

```tsx
import { BenchmarkBoard } from "@sysfield/benchmark-view";
import "@sysfield/benchmark-view/styles.css";

<BenchmarkBoard locale="en" />
```

`locale` 支持 `zh`、`en`，默认中文。组件文案在 `src/i18n.tsx` 维护；宿主传入语言，主题继承宿主 CSS 变量。宿主需加载公共 design tokens、site-shell 样式，并让 Tailwind 扫描本包 `src/`。搜索输入使用 `useId`，支持同页多个实例；SSR 与 hydration 使用相同 locale。

- `apps/website/src/components/benchmark/BenchmarkPage.astro`：生产宿主，统一页面介绍、语言、主题与布局。
- `apps/benchmark`：独立评测站，复用共享外壳，可独立生产部署。
- `tests/browser/benchmark-layout.spec.ts`：主站导航、语言、主题、SSR 与视图高度回归。

本包不请求认证、私有数据或实时比赛结果，不展示虚构成绩。`packages/benchmark/schema` 与离线发布工具仍独立，后续数据接入只扩展本组件及公开发布契约。
