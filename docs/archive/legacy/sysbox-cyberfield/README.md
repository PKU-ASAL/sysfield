# Sysbox → CyberField 架构工作台

本工作台保留 CyberField 兼容名称及当时的源码基线；当前 sysfield monorepo 的应用组织见[架构](../../../architecture.md)。

直接用浏览器打开 [index.html](index.html)。页面内嵌 SVG、样式、讲解数据和交互脚本，离线可用，无需启动控制面。支持六个章节、键盘方向键、自动导览、浅深主题及减少动态效果偏好。

重新生成（Node.js 20.10+）：

```sh
node docs/archive/legacy/sysbox-cyberfield/build.mjs
node docs/archive/legacy/sysbox-cyberfield/build.mjs --audit
```

每次生成同时输出 `index.html` 与 `index-light.html`。两份 HTML 均可在页面内切换主题。

`model.mjs` 保存讲解事实；`geometry.mjs` 构建并记录实体；`build.mjs` 生成页面；`live.js` 控制章节和讲解游标；`page.css` 定义排版。`vendor/` 中的绘图与审计库来自 Anatomy，MIT 许可随附。几何审计覆盖 75 个实体及游标行程上的 21 个位置，同时核验浏览器实际使用的固定绘制顺序。

## 表达方案

Figure：一台有卡片匣、装配龙门、门闩、光学读头与归档抽屉的台式工单设备。前方滑台在六个刻度间移动，表示讲解沿职责边界推进；章节次序不表示系统必须串行执行，动画不显示真实服务健康或性能。

CyberField 决定谁可以使用哪个环境，持久 journal 保存资源意图；Sysbox 收敛具体资源；WireGuard 实施接入；Tetragon 是规范观测的唯一写入者，消费者读取已提交前缀。Sysbox 相邻源码的新宿主执行边界与 CyberField 当前 Compose 的差异单独说明。

75 个实体装配在支撑面上，螺钉、接缝等表面细节附属于各自部件：

- 底座：4 个脚垫、底板、周边凹槽、4 角螺钉、铭牌、刻度条。
- 导轨：2 条轨道、2 个端挡、刻度；2 个滑块、游标滑台、工单卡片。
- 身份卡匣：底盘、后壁、左右侧壁、3 张分级卡片、3 个卡片索引片。
- 持久记录机：底盘、机身、顶盖、出纸槽、纸带、滚花旋钮；纸面规则线及固定螺钉。
- Sysbox 龙门：底盘、2 根立柱、横梁、电机、驱动杆、压头、工件托盘、环境卡匣及散热槽。
- 接入门：底盘、2 根立柱、横梁、3 根栅条、门闩、门锁、门槛。
- 观测读头：底盘、立柱、悬臂、探头、透镜、支撑台、证据卡片。
- 归档柜：底盘、两侧壁、后壁、顶板、2 块隔板、3 个抽屉、6 个把手支点、3 个把手。

所有体块由同一等距投影生成，静态几何只构建一次。读头和抽屉代表源与消费者的职责划分，不代表实际磁盘或服务实例数。

## 内容依据

- CyberField：`48edb7b`，`docs/architecture.md`、`docs/competition.md`、`docs/operations.md`、`api/sysbox.v1.yaml`、`deploy/compose.yaml`。
- 相邻 Sysbox：`ac14e01`，`README.md` 与 `docs/architecture.md` 的“当前执行路径与信任边界清单”。该文档也包含未来重构安排，页面不把这些目标表述为已完成能力。
- 此图是源码架构讲解，不是当前宿主或部署镜像的验收报告。

## 验证

- `--audit`：几何支撑、穿插、覆盖、深度顺序及 21 个游标位置。
- Anatomy `scripts/lines.mjs`：深浅两种主题均无悬空线端。
- Chromium：1440px / 390px、六章切换、键盘、部件点击、自动导览与暂停、主题、减少动态效果及禁用 JavaScript 回退。加载页面没有 HTTP 请求。
- 深浅主题 4 倍细节截图检查；文档链接依赖当前 checkout，页面本身可离线独立打开。

这些验证针对说明页，不会启动 CyberField、Sysbox 或真实环境。
