# Agent Tree

独立实现的 React + TypeScript 组件，根据 affectUI Agent Tree 的公开预览与 API 文档还原。不是官方源码，不保证逐像素一致。无需 shadcn 或 Tailwind；使用 Radix Popover（与 shadcn 常用基础设施一致）、Radix Icons 和 Motion。

## 运行

```sh
npm install
npm run dev
npm run build
npm test
```

打开 http://127.0.0.1:5173 。演示包含亮暗主题、折叠、节点详情、审批、失败重试、排队和运行模拟。

## 移植

复制整个 `src/components/agent-tree` 文件夹（测试文件可不复制），安装：

```sh
npm install motion @radix-ui/react-popover @radix-ui/react-icons
```

```tsx
"use client";
import { useState } from "react";
import { AgentTree, type TreeAgent } from "./components/agent-tree";

export function RunView({ root }: { root: TreeAgent }) {
  const [collapsed, setCollapsed] = useState<string[]>([]);
  return (
    <AgentTree
      root={root}
      collapsed={collapsed}
      onCollapsedChange={setCollapsed}
      onSelect={(agent) => console.log("selected", agent.id)}
      onResolve={(agent, action) => {
        // 调用业务 API，然后由父组件更新 root。
        console.log(agent.id, action);
      }}
      formatCost={(amount) => `$${amount.toFixed(2)}`}
      style="clean" // 或 "classic"
    />
  );
}
```

## AgentTreeProps

| 属性              | 类型                       | 默认 / 说明                                                      |
| ----------------- | -------------------------- | ---------------------------------------------------------------- |
| root              | TreeAgent                  | 必填，完整树                                                     |
| collapsed         | string[]                   | 可选，受控折叠 ID                                                |
| defaultCollapsed  | string[]                   | `[]`，非受控初始折叠                                             |
| onCollapsedChange | (ids: string[]) => void    | 展开/折叠回调                                                    |
| onSelect          | (agent: TreeAgent) => void | 传入后卡片可点击、可用 Enter 选择                                |
| onResolve         | (agent, action) => void    | action 为 approve / reject / retry / dismiss；不传时弹窗操作禁用 |
| now               | number                     | 毫秒时间戳；不传时存在 running 节点便每秒刷新                    |
| formatCost        | (amount: number) => string | 美元两位小数；也可输出 credits                                   |
| title             | string                     | Agents                                                           |
| className         | string                     | 根节点额外类名                                                   |

## TreeAgent

```ts
interface TreeAgent {
  id: string; // 整棵树唯一且稳定
  name: string;
  task: string;
  model?: string;
  avatar?: React.ReactNode; // 字符串作为图片 URL，其余作为 React 节点
  tools?: React.ReactNode[];
  status: "queued" | "running" | "waiting" | "done" | "failed" | "stopped";
  ask?: string;
  error?: string;
  cost?: number; // 仅自身费用，勿预先汇总
  started?: number; // Unix 毫秒
  ended?: number; // 完成/失败/停止后提供，冻结耗时
  children?: TreeAgent[];
}
```

`avatar`、`tools` 的细分类型未在官网公开，以上是本实现的约定，其余公开属性名和回调签名按文档对齐。

`onResolve` 只发出事件，不偷偷修改传入数据。重试建议保留失败节点，并在同一父节点下加入新 ID 的节点；演示页已实现。树更新使用不可变数据。费用始终遍历完整树，折叠不改变总额。终态应设置 `ended`。

## 样式与行为

- 从组件容器宽度 560px 开始横向显示第一层，小于此宽度使用纵向缩进。
- CSS 已随组件自动导入。深色支持祖先 `.dark` 或 `[data-theme="dark"]`；对话框通过 portal 放入 body，主题应设置在 html 或 body 上。
- 使用 `--ui-agtc-link` 覆盖连线颜色，默认 `#82bcff`。
- 卡片和连接线带进出场动画，连线通过 DOM 测量跟随位置变化，支持 reduced motion。
- tree/treeitem/group 语义、展开状态、实时汇总播报；折叠按钮支持 Enter/Space；锚定浮层、默认聚焦主操作、Escape 关闭并恢复焦点。
- Demo 的 Clean / Classic 是本地样式示例，不是官网公开 AgentTree prop。

## 对照验证与边界

在 760px 宽容器下，原版 Clean 与本地完整七节点树的实测几何一致：

| 节点         | 相对组件 x/y | 宽 × 高   |
| ------------ | ------------ | --------- |
| Orchestrator | 256 / 36     | 216 × 112 |
| Researcher   | 0 / 188      | 216 × 112 |
| Writer       | 256 / 188    | 216 × 112 |
| Coder        | 512 / 188    | 216 × 112 |
| Scraper      | 32 / 312     | 216 × 112 |
| Analyst      | 32 / 436     | 216 × 112 |
| Tester       | 544 / 312    | 216 × 112 |

组件整体 760 × 548。标题行高 20px、标题下方 16px、一级垂直间距 40px、深层缩进 32px、节点间距 12px。连线路径也按公开 DOM 测量值对齐。

演示默认以 4 倍速自动运行：现实约 1.5s 出现 Researcher、约 2.75s 出现 Writer、之后依次出现孙节点；组件内显示的耗时仍按 Agent 的模拟时间计算。点击 Reset 从头播放。数据新增后先画线，卡片延迟 160ms 以 360ms 的入场动画浮入；同批节点错峰入场，已有节点移动时连线逐帧跟随。点击 Reset 从头播放。场景按钮显示完整静态树；点击审批操作会暂停自动模拟，避免覆盖用户选择。

品牌标记来自公开预览中直接可见的 SVG，仅供对应品牌的识别与演示，不属于本组件原创。它们只在 demo 中使用；组件自带标题 spark 标记也来自公开渲染。Inter 通过 `@fontsource-variable/inter` 本地加载，移植时如需相同字形，请安装并导入它。

这仍是独立实现，不是官方 Pro 源码，也没有绕过访问限制。已对齐上述静态几何及主要交互，但没有完成所有主题、尺寸、动画帧的逐像素零差验证，不将其表述为已证明的严格 1:1。此组件面向少量 Agent 的运行树，未做大规模虚拟化。
