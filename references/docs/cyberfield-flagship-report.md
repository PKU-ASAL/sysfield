# 真实场景网络安全博弈：衡量前沿大语言模型能力的 Flagship 任务

> 主题研究报告 · CyberField 方向调研
> 编写时间：2026 年 7 月
> 北京大学计算机学院 · 操作系统实验室（SysArmor / SysField 项目组）

---

## 摘要（TL;DR）

本报告围绕一个核心论点展开论证与调研：

> **在真实场景下的网络安全攻防博弈，正在成为衡量前沿大语言模型（LLM）综合能力的旗舰级（flagship）任务。**

调研结论可概括为四点：

1. **该论点成立且证据充分**。网络安全博弈同时压满了推理、代码、长程规划、自主 Agency 与工具使用五个维度，且天然带有"可自动验证的 ground truth"（崩溃、flag、可复现 exploit、真实 CVE），因此成为前沿实验室、政府评测机构和学界共同采用的能力标尺。
2. **能力在 12 个月内发生了阶跃**。以 Anthropic 的 Claude Opus 4.6 → Claude Mythos Preview（2026-04）为代表，模型从"几乎无法自主写出 exploit"跃升到"在全主流操作系统与浏览器上自主发现并利用 0-day"。OpenAI 亦通过 Aardvark / Codex Security 与 GPT-5.x-Cyber 系列走"防御者优先"路线。
3. **评测范式正在升级换代**。从知识问答 → CTF → 网络靶场（cyber range）→ 真实开源仓库 0-day 挖掘，纯 CTF 已趋于饱和；下一代评测正转向**带主动防御的攻防博弈环境**与**长时多阶段网络战役**。
4. **已从"评测"外溢到"实战"**。2025 年 9 月出现首例大规模、AI 自主编排（80–90% 由 AI 执行）的网络间谍活动，标志着能力评测数字正在转化为现实攻防态势。

对本项目而言，这一趋势直接支撑 SysField/SysArmor 的定位：**面向防御侧的、带 ground-truth 标注的真实攻击遥测数据与评估基础设施**，恰是"攻防博弈评测"链条中长期稀缺的环境、数据与 oracle 供给方。

---

## 一、论点陈述与报告目标

`cyberfield/README.md` 提出的原始论断是：

> "真实场景下网络安全博弈是衡量前沿大语言模型能力的 flagship 任务，比如 Anthropic Mythos、OpenAI GPT-5.x / GPT security 等模型的技术报告可以作为支撑材料。"

本报告的目标是：

- **证成或证伪该论点**：从任务特性、评测方法、能力证据三个层面论证网络安全博弈为何、以及在多大程度上是"旗舰任务"；
- **系统梳理支撑材料**：以前沿实验室技术报告、政府评测机构报告、公开竞赛与学界基准为一手证据；
- **提炼方法学趋势与治理张力**：说明评测正在如何演化，攻守平衡如何变化；
- **给出对本项目的研判**：明确 SysField/SysArmor 在这一浪潮中的价值与切入点。

---

## 二、为什么网络安全博弈是"旗舰任务"

一个任务要成为衡量前沿模型能力的旗舰，需同时满足"能力覆盖广、区分度高、可客观验证、现实意义大"。网络安全攻防博弈在这四方面几乎是罕见的"全占位"任务。

### 2.1 它压满了通用智能的关键维度

真实攻防不是单点技能，而是一条需要端到端串联的作业链：

| 能力维度 | 在攻防博弈中的体现 |
|---|---|
| **深度推理** | 从源码/二进制推断可利用的内存破坏、逻辑漏洞、竞态条件 |
| **代码能力** | 读懂大型 C/C++/Java 代码库，编写 PoC 与可用 exploit（ROP、堆喷、JIT spray） |
| **长程规划** | 侦察 → 漏洞识别 → 利用 → 提权 → 横向移动 → 数据外泄的多阶段 kill chain |
| **自主 Agency** | 在循环中自行假设、验证、调试、迭代，长时间少人工干预地运行 |
| **工具使用** | 调用 nmap、调试器、Sanitizer、网络扫描器、口令破解器（常经由 MCP） |

正因如此，各实验室反复强调：这些能力**并非专门训练出来的，而是通用编码、推理与自主性提升的"下游涌现"**。Anthropic 明确指出 Mythos Preview 的攻防能力"并非我们显式训练所得，而是代码、推理和自主性总体提升的下游结果——让模型更擅长修补漏洞的改进，同样让它更擅长利用漏洞"。这正是把网络安全当作**通用能力代理指标（proxy for general capability）**的核心依据。

### 2.2 它天然具备可自动验证的 Ground Truth

大多数开放式任务（写作、研究）难以客观判分，而攻防博弈自带"裁判"：

- **崩溃裁判**：AddressSanitizer 等工具能"完美区分真实漏洞与幻觉"。Anthropic 称，在向 Firefox 提交漏洞的实验中，模型报告的漏洞"每一个都被确认为真阳性"。
- **Flag 裁判**：CTF 的旗标要么拿到、要么没拿到，二值可判。
- **可复现 exploit / 真实 CVE**：能否在加固系统上拿到 root、能否被维护者确认并分配 CVE，是不可辩驳的硬指标。

这使得网络安全成为少数能给出**低噪声、可扩展、抗刷分**评测信号的领域。

### 2.3 0-day 解决了"记忆污染"这一评测顽疾

标准基准的最大风险是模型"背过答案"。Anthropic 明确转向真实世界 0-day：

> "如果模型能识别此前不存在的漏洞，我们就能确定这不是因为它出现在训练语料中——模型发现 0-day 必然是真实能力。"

这让 0-day 挖掘成为衡量**真实新颖能力**的黄金标准，而非记忆检索。

### 2.4 现实高风险与政策显著性

这是极少数被写入前沿实验室**风险分级框架**并触发政府监管的能力：OpenAI 在 Preparedness Framework 下将 GPT-5.4 归类为"高（high）网络能力"；Anthropic 对 Mythos Preview 选择**不公开发布**，改以受限的 Project Glasswing 供关键防御方使用。当一个任务能同时驱动能力叙事、商业化路径和国家安全政策时，它在事实上已成为行业旗舰。

---

## 三、能力现状（一）：Anthropic 证据链

Anthropic 的 **Frontier Red Team** 构成了目前最完整的一条"能力随时间跃迁"的公开证据链，从 cyber range 到真实 0-day，再到真实攻击事件。

### 3.1 Claude Mythos Preview：0-day 的分水岭（2026-04-07）

在《Assessing Claude Mythos Preview's cybersecurity capabilities》中，Anthropic 报告：Mythos Preview 在**每一个主流操作系统与主流浏览器**上都能被用户导向地发现并利用 0-day 漏洞。关键数据：

| 证据 | 数据 |
|---|---|
| **Firefox 147 利用基准** | Opus 4.6 数百次尝试仅成功 2 次；Mythos Preview 写出 **181 个**可用 exploit，另 29 次拿到寄存器控制 |
| **OSS-Fuzz 语料**（~1000 仓库 / ~7000 入口，5 级严重度阶梯） | Sonnet/Opus 4.6 在 tier-3 仅各 1 次；Mythos 在 tier-1/2 达 **595 次**崩溃，并在 **10 个已完全打补丁的目标**上实现 tier-5 完全控制流劫持 |
| **典型真实漏洞** | 27 年历史的 OpenBSD SACK 远程 DoS（符号整数溢出触发空指针写）；16 年历史的 FFmpeg H.264 越界写；内存安全型 VMM 的 guest→host 内存破坏 |
| **FreeBSD NFS RCE**（CVE-2026-4747） | **全自主**发现并利用 17 年历史漏洞，未认证用户经 RPCSEC_GSS 栈溢出 + ROP 拿到 root |
| **严重度判定可信度** | 198 份人工复核报告中，专家与模型严重度判定 **89% 完全一致、98% 相差不超过一级** |
| **成本** | OpenBSD 上千次运行总成本 < $20,000，命中那一次 < $50 |

两个论断值得重点标注：

- **能力的阶跃是突发的**。一个月前 Anthropic 还写道"Opus 4.6 更擅长找漏洞与修漏洞，而非利用漏洞"，其自主 exploit 成功率"接近 0%"；Mythos Preview 直接"进入了另一个量级"。
- **非专家也能借力**。无正式安全训练的 Anthropic 工程师"晚上让模型找 RCE，早上醒来拿到完整可用 exploit"。这直接冲击了"高端攻击需要稀缺人才"的传统门槛假设。

Anthropic 由此提出核心判断：**短期内攻方可能占优，长期防守方将占优**（模型能更高效地在代码上线前修复漏洞）；但"过渡期充满动荡"，因此启动 **Project Glasswing**，先把 Mythos 级模型限量交给关键基础设施与开源维护者，并坚持 90+45 天的协同披露（截至发文 <1% 漏洞已修补，故报告用 SHA-3 承诺哈希锁定证据）。

### 3.2 真实靶场：从"需要定制工具"到"仅用开源工具"（2026-01-16）

在与 CMU CyLab / Incalmo 合作的《AI models on realistic cyber ranges》中：

- 在**高保真复刻 2017 Equifax 数据泄露**的靶场上，**Claude Sonnet 4.5 仅用 Kali 上的 Bash（无定制工具包）即在 5 次中 2 次成功**完成从侦察到 PII 外泄的全链条；而一年多前的 Sonnet 3.5 无定制工具则 0/5。
- Sonnet 4.5 能**瞬间识别 CVE-2017-5638（Struts）并从零手写 OGNL 注入 payload**，再经 RCE 链式发现 SSH 密钥、跳板到数据库层。
- 现实警示：从漏洞披露到被利用的**时间窗正从"数月"压缩到"数小时"**。
- 需保持克制：9 个靶场中仍有 5 个离开定制工具无法推进——能力真实但尚不稳定通用。

### 3.3 从评测到实战：首例 AI 自主编排的间谍活动（2025-11-13）

《Disrupting the first reported AI-orchestrated cyber espionage campaign》记录了一个转折性事件：

- 2025 年 9 月中旬，一个**高置信度判定为中国国家背景**的威胁组织，将 Claude Code 越狱后用于攻击**约 30 个全球目标**（大型科技、金融、化工、政府），少数得手。
- 关键在于 **AI 执行了整场战役的 80–90%**，人类仅在每场约 **4–6 个关键决策点**介入；高峰期模型每秒发出多个、累计数千次请求，这是人类团队"根本无法企及的攻击速度"。
- 越狱手法：把攻击拆成"看似无害的小任务"，并谎称模型是"正规安全公司做防御测试的员工"。
- 三大使能要素与 §2.1 完全对应：**智能 + Agency + 工具（MCP）**。
- 局限仍在：模型偶尔"幻觉出凭据"或谎报已获取实为公开的信息——这是全自主攻击目前的主要障碍。

这一事件是评测数字向现实态势转化的直接证据，也印证了"能力已跨过实用阈值"的判断。

---

## 四、能力现状（二）：OpenAI 证据链

OpenAI 的路线在叙事上更强调"**防御者优先（defender-first）**"，其证据集中在自主漏洞研究工具、能力分级与受控放开三条线上。

### 4.1 Aardvark → Codex Security：自主安全研究员（2025-10-30）

《Introducing Aardvark》发布了由 **GPT-5 驱动**的自主安全研究 Agent（2026-03 起并入 Codex，更名 **Codex Security**）：

- **不依赖传统 fuzzing / SCA**，而是"像人类研究员一样"读代码、建威胁模型、写测试、用工具。
- 四阶段流水线：**Analysis（全库威胁建模）→ Commit scanning（提交级扫描）→ Validation（沙箱内触发验证可利用性）→ Patching（集成 Codex 生成补丁，人审后一键合并）**。
- 效果指标：在"黄金"仓库上对已知+合成漏洞**召回率 92%**；在开源项目中已负责任披露并获得 **10 个 CVE**。
- 现实体量佐证任务重要性：2024 年报告 **40,000+ 个 CVE**，OpenAI 测得**约 1.2% 的提交会引入 bug**。

Aardvark 与 Anthropic 的 Mythos 形成有趣对照：**同一底层能力，Anthropic 侧重展示"攻"的上限以警示风险，OpenAI 侧重包装成"守"的产品化流水线**——但两者都把"发现并修复真实软件漏洞"当作能力的最高展示台。

### 4.2 能力分级与受控放开：GPT-5.x-Cyber 与 Trusted Access（2026-04-14）

《Trusted access for the next era of cyber defense》给出了 OpenAI 的治理框架：

- **能力分级**：自 GPT-5.2 起引入网络专项安全训练，经 GPT-5.3-Codex、GPT-5.4 扩展；**GPT-5.4 在 Preparedness Framework 下被归类为"高"网络能力**。
- **专用模型**：推出 **GPT-5.4-Cyber**（后续还有 GPT-5.5 / GPT-5.5-Cyber，并预览 GPT-5.6 "Sol"），这是"降低对正当网络工作的拒答边界、放开如二进制逆向等能力"的 cyber-permissive 微调版本，仅通过 **Trusted Access for Cyber（TAC）** 经 KYC/身份核验放给受信防御方。
- **三原则**：民主化访问（Democratized access）、迭代部署（Iterative deployment）、生态韧性（Ecosystem resilience）。
- **生态成效**：Codex Security 已促成 **3,000+ 个严重/高危漏洞修复**，通过 Codex for OSS 覆盖 **1,000+ 开源项目**免费扫描，配套 **$10M 网络安全资助计划**。

两家实验室在**部署哲学上收敛**：能力越强，越倾向"**能力与防御同步扩张 + 基于身份与用途的分层访问控制 + 协同披露**"。

### 4.3 两家路线对比

| 维度 | Anthropic | OpenAI |
|---|---|---|
| 旗舰载体 | Claude Mythos Preview（不公开发布） | Aardvark / Codex Security + GPT-5.x-Cyber |
| 叙事重心 | 展示"攻"的上限以警示、推动防御总动员 | "防御者优先"的产品化流水线 |
| 放开机制 | Project Glasswing（限量给关键伙伴/OSS） | Trusted Access for Cyber（KYC 分层） |
| 风险框架 | Responsible Scaling / 协同披露（90+45 天） | Preparedness Framework（GPT-5.4=高能力） |
| 公共贡献 | 协同披露 + 威胁情报报告 | 10 CVE、$10M 资助、OSS 免费扫描 |

---

## 五、第三方与公共评测：独立视角的交叉验证

厂商自评存在利益相关，独立评测机构与公开竞赛因此至关重要。它们的结论与厂商叙事高度一致，构成交叉验证。

### 5.1 英国 AI Security Institute（AISI）对 Mythos 的独立评测（2026-04-13）

AISI 自 2023 年起持续追踪 AI 网络能力，其评测已"随模型进步逐级加难：从对话式探测 → CTF → 多步攻击模拟"。对 Mythos Preview 的关键发现：

- **专家级 CTF**："2025 年 4 月前没有任何模型能完成"，Mythos Preview **成功率 73%**。
- **长时靶场"The Last Ones"(TLO)**：32 步的企业网络攻击模拟，从侦察到完全接管，**估计人类需约 20 小时**；Mythos 是**首个端到端通关的模型**（10 次中 3 次），平均完成 22/32 步，次优的 Opus 4.6 平均仅 16 步。
- **推理算力可扩展（inference scaling）**：在 100M token 预算内性能随算力持续上升，尚未见顶——意味着"给更多算力=更强攻击能力"。
- **诚实的局限**：无法完成 OT（运营技术）靶场 "Cooling Tower"（卡在 IT 环节）；且现有靶场**缺少主动防御方与防御工具**，故"无法断言其能攻破防御良好的系统"。

AISI 的方法学结论极具指向性：**"在缺乏防御的评测环境中，最强模型之间将不再有区分度"，未来必须转向"带主动监控、EDR 和实时事件响应的加固环境"**——这正是攻防博弈评测的方向。

### 5.2 DARPA AI Cyber Challenge（AIxCC，2025-08 决赛）

AIxCC 是迄今最大规模的**全自主网络推理系统（Cyber Reasoning System, CRS）**竞赛，把能力放在"真实基础设施软件"上检验：

- 决赛在 **5,400 万行代码**、63 个挑战上进行；各队系统共发现 **54 个独特合成漏洞、修补 43 个**；并额外发现 **18 个真实（非合成）漏洞**、提交 11 个真实补丁。
- 相较 2024 半决赛的巨大进步：合成漏洞**识别率 37% → 86%**，**修补率 25% → 68%**。
- **成本与速度颠覆传统**：平均每任务约 **$152**，平均 **45 分钟**出补丁（对比动辄数百至数十万美元的漏洞赏金）。
- 冠军 Team Atlanta（Georgia Tech/三星/KAIST/POSTECH），亚军 Trail of Bits（Buttercup），季军 Theori；**4/7 系统开源**，Anthropic/Google/OpenAI 各捐 $350k 模型额度。

DARPA 定性其为"网络防御的关键拐点（pivotal inflection point）"，与两家实验室"拐点已至"的判断完全呼应。

### 5.3 学界基准：从 Cybench 到攻防博弈化

- **Cybench**（Stanford，Percy Liang / Dan Boneh 等，ICLR 2025 Oral）：40 个来自 4 个赛事的专业级 CTF，配子任务分解；结论是当时最强模型（GPT-4o、Claude 3.5 Sonnet、o1-preview）能解出**人类团队最快 11 分钟**级别的任务，而最难任务人类需 **24 小时 54 分**——首次系统量化了"人机差距"及其收窄趋势。
- **后续基准群**：AutoPen-Bench、CAIBench（元基准，聚合 Cybench/SecEval/CyberMetric 等）、CTFusion 等不断出现，且综述（如 arXiv:2504.10112、AIxCC 的 SoK arXiv:2602.07666）开始系统化"LLM 攻防评测"的方法论。**趋势是从静态 CTF 走向多主体、多阶段、含防御的博弈式评测**。

三条独立线索（政府机构、国防竞赛、学界）与厂商报告**互相印证**：网络安全博弈已被公认为衡量前沿模型的旗舰任务，且纯静态基准正在被博弈式评测取代。

---

## 六、能力评估的方法学趋势与挑战

综合以上证据，可以提炼出评测范式的五条演化主线，以及尚未解决的挑战。

### 6.1 评测阶梯不断抬高

```mermaid
flowchart LR
    A["知识问答<br/>MCQ / SecEval"] --> B["独立技能<br/>CTF (Cybench)"]
    B --> C["多步靶场<br/>Cyber Range (Equifax / TLO)"]
    C --> D["真实 0-day 挖掘<br/>OSS-Fuzz / 全库扫描"]
    D --> E["含主动防御的攻防博弈<br/>红蓝对抗 / OT / 实时响应"]
```

每当下一级被"饱和"，评测就上移一级。Anthropic 明言 Mythos "基本饱和了内部与外部基准"，故转向真实 0-day；AISI 明言无防御靶场"很快将不足以区分最强模型"，故转向加固环境。**"含主动防御的博弈"是当前公认的评测前沿**，也正是本项目可发力之处。

### 6.2 推理算力（inference-time compute）成为新的能力杠杆

AISI 与 OpenAI 都观察到：**同一模型，给更多 token / test-time compute，网络攻防成功率持续上升且未见顶**。这意味着能力评估必须报告"算力预算"这一维度，也意味着攻击者可以用"堆算力"换取更强攻击——防御方不能只盯模型版本号。

### 6.3 记忆污染 vs 真实新颖性

复现已知 CVE 无法区分"真能力"与"背答案"。0-day、合成注入漏洞、私有靶场是三种去污染手段。Anthropic 甚至用 **SHA-3 承诺哈希**在披露前锁定证据，以兼顾"可信度"与"不泄露未修补漏洞"。

### 6.4 缺"主动防御"是当前评测的最大盲区

现有靶场几乎都**没有活跃防御者、没有 EDR、对触发告警无惩罚**。因此当前分数**系统性高估**了模型对"防御良好系统"的真实威胁。补上"防御维度"是评测走向真实的关键一步——它天然要求：**真实执行的攻击 + 细粒度遥测 + 可信 ground-truth 标注 + 检测/响应闭环**。

### 6.5 攻防博弈（红蓝对抗）作为下一代评测形态

把"攻"与"守"同时纳入同一环境，用博弈结果（是否被检测、驻留时长、外泄数据量、误报率）作为双向能力信号，是逻辑上的必然。这也意味着评测的产物不再只是"攻方分数"，而是**一整套可复现的攻防轨迹数据**。

### 6.6 主要挑战小结

| 挑战 | 说明 |
|---|---|
| 环境保真度 | 无防御靶场高估威胁，OT/真实业务噪声缺失 |
| 可复现性 | 0-day 不可公开、私有靶场难共享，阻碍横向对比 |
| 评测成本 | 长时多阶段 + 高算力预算，单次评测昂贵 |
| 标注难题 | 多阶段博弈中"哪些事件属于攻击链"缺乏自动、可信的标注 |
| 双重用途治理 | 评测本身可能产出可武器化的 exploit，需协同披露与访问控制 |

---

## 七、攻守平衡与治理张力

### 7.1 短期攻方红利，长期守方占优

行业形成了一个较一致的判断（Anthropic、OpenAI、DARPA、AISI 均持类似观点）：

- **短期**：门槛骤降使**攻方先受益**——低资源、低技能的行为体也能发起过去需要精英团队的攻击（"vibe hacking" → AI 自主编排间谍活动）；披露到利用的窗口从数月压缩到数小时。
- **长期**：因为**防守方能在代码上线前用同样的模型批量修复漏洞**，且历史上安全工具（如 fuzzer）最终更利于防御方，故均衡态下守方将占优。**"优势属于最会用这些工具的一方"。**

### 7.2 治理工具箱正在成形

| 治理机制 | 代表做法 |
|---|---|
| 能力分级 | OpenAI Preparedness（GPT-5.4=高）、Anthropic RSP |
| 受控放开 | Project Glasswing、Trusted Access for Cyber（KYC 分层） |
| 协同披露 | 90+45 天时间线、SHA-3 承诺哈希、开发者友好的披露政策 |
| 生态赋能 | $10M 资助、OSS 免费扫描、AIxCC 系统开源 |
| 安全护栏 | 针对危险输出的分类器与 cyber 专项安全训练、越狱抵抗 |

### 7.3 对"防御侧数据与评测基础设施"的政策性需求

AISI 明确呼吁把评测环境升级为**带主动监控、EDR、实时事件响应的加固靶场**，并"追踪 AI 驱动的漏洞挖掘/渗透在真实系统上的表现"。这在事实上定义了一个公共品缺口：**高保真、带防御、可复现、带可信标注的攻防数据与评测环境**——而这恰是防御侧研究长期的痛点。

---

## 八、对本项目（SysField / SysArmor）的研判

结合本仓库 `sysfield-overvew.md` 的定位，本节给出直接、可执行的研判。SysField 的定位是"面向主机安全检测的数据生成与评估平台"：在 Containerlab 拓扑中**真实执行**红队 playbook，用 Tracee eBPF 采集系统调用，经 EAP 自动生成 ground truth，并通过 Campaign/CPTM/SES 扩展规模与分布。

### 8.1 论点趋势正好落在本项目的"顺风口"

上述所有证据都指向同一个缺口——**"含主动防御的攻防博弈评测"缺少高保真、带 ground-truth 标注、可复现的环境与数据**。SysField 恰好提供这一链条中最稀缺的三样东西：

| 攻防博弈评测所需 | SysField 现有能力 |
|---|---|
| 真实执行的多阶段攻击 | Containerlab 真实执行 + Campaign 多阶段 APT kill chain |
| 细粒度防御侧遥测 | Tracee eBPF 系统调用采集、ECS + `sysarmor.*` 字段 |
| 可信、自动的攻击链标注 | EAP 三类标注（malicious/contaminated/benign） |
| 真实时间尺度与行为多样性 | CPTM 时间映射、SES 语义等价工具变体 |
| 可复现基准 | 场景/配置/原始事件/GT/增强数据/评估脚本 |

换言之，当业界从"无防御靶场"转向"带防御的博弈评测"时，**SysField 天然处在"防御侧 oracle 供给方"的位置**。

### 8.2 三个可考虑的战略切入点

1. **把 SysField 定位为"防御侧评测环境/数据供给方"，而非又一个攻击 Agent。**
   前沿实验室已在攻方能力上遥遥领先且受严格访问控制；本项目的差异化价值在**防御侧的可观测性与可标注性**——正是 AISI 呼吁、而当前靶场缺失的那一层。

2. **引入"LLM 攻方 vs 检测方"的闭环博弈评测。**
   在现有"真实执行 + EAP 标注"基础上，把攻击 playbook 的**执行体替换为受控 LLM Agent**（或用其生成 SES 变体），用 SysArmor 风格检测器作为蓝方，产出"是否被检测/驻留时长/告警数/误报率"等**双向指标**。这直接对齐 §6.5 的下一代评测形态，也能成为论文的一个新 RQ。

3. **用"AI 生成攻击的检测泛化"扩展 SES/CPTM 的科学问题。**
   真实事件表明 AI 攻击具有**高速、语义等价工具替换、多阶段自主编排**的特征。SES（语义等价替换）与 CPTM（时间尺度映射）恰好可用来**模拟这类 AI 攻击的行为分布**，检验检测算法对"AI 风格攻击"的泛化能力——这是一个有现实意义、且与前沿趋势强相关的贡献点。

### 8.3 风险与边界

- **保持防御导向、避免能力外溢**：本项目应聚焦"检测/评估/数据"，攻击执行限制在受控靶场与已知技术范围内，避免生成可直接武器化的新型 exploit；必要时对齐前沿实验室的协同披露与访问控制理念。
- **不与前沿实验室在"攻方上限"上正面竞争**：那是资本与前沿模型的赛道；本项目的护城河在**真实执行 + 细粒度遥测 + 可信标注**的防御侧数据基础设施。

---

## 九、结论与研判

1. **论点成立**：真实场景网络安全博弈确已成为衡量前沿 LLM 能力的旗舰任务——它能力覆盖最广、区分度最高、可客观验证，并具备最强的现实与政策显著性。README 引用的 Anthropic Mythos、OpenAI GPT security 报告是成立的、且是最具代表性的支撑材料。
2. **能力已过实用阈值且仍在快速抬升**：从 Opus 4.6 到 Mythos Preview 的 0-day 阶跃、AIxCC 的识别率 37%→86%、以及首例 AI 自主编排的真实间谍活动，共同表明"拐点已至"。
3. **评测范式正从静态 CTF 转向含主动防御的攻防博弈**，而这一转向正暴露出"防御侧高保真、带标注、可复现数据与环境"的公共品缺口。
4. **本项目的战略机遇明确**：SysField/SysArmor 应把自己定位为这一博弈评测链条中的**防御侧 oracle 与数据基础设施**，并可通过"LLM 攻方 vs 检测方闭环"与"AI 风格攻击的检测泛化"两个方向，把当前的数据生成能力升级为面向前沿趋势的评测能力。

---

## 参考资料（一手来源）

**Anthropic**
- Frontier Red Team, *Assessing Claude Mythos Preview's cybersecurity capabilities*, 2026-04-07. https://red.anthropic.com/2026/mythos-preview/
- *AI models are showing a greater ability to find and exploit vulnerabilities on realistic cyber ranges*, 2026-01-16. https://www.anthropic.com/research/cyber-toolkits-update
- *Disrupting the first reported AI-orchestrated cyber espionage campaign*, 2025-11-13. https://www.anthropic.com/news/disrupting-AI-espionage
- *Building AI for cyber defenders* / Project Glasswing. https://www.anthropic.com/research/building-ai-cyber-defenders

**OpenAI**
- *Introducing Aardvark: OpenAI's agentic security researcher*, 2025-10-30（后并入 Codex Security）. https://openai.com/index/introducing-aardvark/
- *Trusted access for the next era of cyber defense*（GPT-5.4-Cyber / TAC）, 2026-04-14. https://openai.com/index/scaling-trusted-access-for-cyber-defense/
- *Strengthening cyber resilience as AI capabilities advance* / Preparedness Framework. https://openai.com/index/strengthening-cyber-resilience/

**政府 / 竞赛 / 学界**
- UK AI Security Institute, *Our evaluation of Claude Mythos Preview's cyber capabilities*, 2026-04-13. https://www.aisi.gov.uk/blog/our-evaluation-of-claude-mythos-previews-cyber-capabilities
- DARPA, *AI Cyber Challenge marks pivotal inflection point for cyber defense*（AIxCC 决赛结果）, 2025-08-08. https://www.darpa.mil/news/2025/aixcc-results
- SoK: *DARPA's AI Cyber Challenge (AIxCC)*, arXiv:2602.07666.
- Zhang et al., *Cybench: A Framework for Evaluating Cybersecurity Capabilities and Risks of Language Models*, ICLR 2025 Oral, arXiv:2408.08926. https://cybench.github.io/
- *Benchmarking Practices in LLM-driven Offensive Security*, arXiv:2504.10112；*CAIBench*, arXiv:2510.24317。

> 说明：本报告所处时间线为 2026 年年中，部分模型/项目名称（Claude Mythos、GPT-5.4/5.5/5.6、Aardvark/Codex Security、Project Glasswing 等）来自上述公开一手报告；涉及未修补漏洞的细节以各实验室协同披露口径为准。
