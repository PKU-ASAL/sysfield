// Reading order, not an execution scheduler or a simulation of production state.
export const chapters = [
  {
    id: "identity",
    short: "比赛身份",
    owner: "CyberField",
    part: "卡片匣",
    x: -125,
    title: "先决定：谁，能使用哪个环境。",
    lead: "Sysbox 理解资源拓扑；CyberField 在它之上加入比赛、身份、席位、计分和授权。一次环境操作，先经过这层业务决策。",
    flow: ["浏览器 / CLI", "认证与授权", "Campaign · Match · Assignment"],
    facts: [
      [
        "Campaign",
        "比赛容器：冻结策略、赛题 revision、时间窗和模式。只有显式 open 后，才允许创建运行资源。",
      ],
      [
        "Match",
        "固定参赛席位的归属。Offensive 是一支红队；Adversarial 是一个固定红蓝配对。一个 Match 聚合多个有序环境。",
      ],
      [
        "Assignment",
        "具体环境及其生命周期，每个环境只属于一个 Match。重置改变 generation；重新导入创建新的 Assignment 和运行身份。",
      ],
    ],
    invariant:
      "席位属于 Match。接入、计分和观测授权都必须定位到当前 Match 与确切的 Assignment。",
    detail:
      "浏览器通过 React/Vite 前端访问 Go 模块化单体；HTTP 适配器进入 app 用例，再调用 core 的纯业务规则及窄端口。PostgreSQL 保存比赛事实。前端使用 HttpOnly session 与 CSRF 校验，Agent 凭据还绑定 scope、generation、成员关系和有效窗口。",
    source: ["architecture", "competition"],
  },
  {
    id: "intent",
    short: "持久意图",
    owner: "CyberField + PostgreSQL",
    part: "工单记录机",
    x: -75,
    title: "先记下要做什么，再交给执行器。",
    lead: "数据库事务能原子提交比赛状态，却不能把容器启动也包进同一个事务。CyberField 用持久 journal 跨越这条边界。",
    flow: ["业务事务", "资源 journal", "后台控制器", "Sysbox 契约"],
    facts: [
      [
        "原子提交",
        "生命周期状态、事件与相关簿记一起提交。CAS 竞争失败者不追加事件；事件写入失败则整笔事务回滚。",
      ],
      [
        "可恢复执行",
        "Apply 固定 revision、输入摘要、幂等 key 和期限。若回复丢失、受理结果未知，重用原 key 与原 payload 核对结果。",
      ],
      [
        "清理证据",
        "Destroy 受理不等于释放。要确认 run 完成和权威资源清单为空；单独一次 404 不能证明资源已经消失。",
      ],
    ],
    invariant:
      "重启后从持久意图继续核对；这里保证可恢复编排，不承诺跨系统 exactly-once。",
    detail:
      "CyberField 控制器与承接 Agent 的 Sysbox API 各保持单实例。1–64 个控制器 worker 只改变执行并行度，不把系统变成多控制器 HA。只有 assignment_cleanup=complete 才证明环境资源完成释放。",
    source: ["architecture", "sysboxContract", "operations"],
  },
  {
    id: "runtime",
    short: "环境收敛",
    owner: "Sysbox",
    part: "装配龙门",
    x: -25,
    title: "把声明的拓扑，变成可用的资源。",
    lead: "这里的 Sysbox 是项目自己的 HCL 拓扑编排器。它接收不可变配置版本与输入，管理节点、镜像、网络及初始化，并核对执行结果。",
    flow: [
      "HCL / revision + inputs",
      "Sysbox API / Run",
      "Agent / 宿主执行",
      "Provider / 资源",
    ],
    facts: [
      [
        "配置与计划",
        "解析 HCL、变量和依赖；资源引擎观察实际状态，计算与期望的差距，再按依赖执行和验证。",
      ],
      [
        "Provider",
        "Docker、Linux 网络、Firecracker、libvirt 对应不同底层能力。CyberField 默认配置启用 Docker / network；VM provider 需要另行配置与验证。",
      ],
      [
        "就绪与回执",
        "受理返回的 run 只是工作身份。初始化、检查和完成证据决定后续状态；CyberField 再据此推进 Assignment。",
      ],
    ],
    invariant:
      "Sysbox 回答“资源是否收敛”；CyberField 回答“这场比赛现在是否允许这样做”。",
    detail:
      "两个 PostgreSQL 分工明确：CyberField 库记录比赛、席位、授权、分数和资源 journal；Sysbox 库与 home 保存执行相关状态、资源归属、运行记录及制品。不能靠删除其中一边的记录来宣布另一边已经清理。",
    source: ["sysboxContract", "compose", "sysboxArchitecture"],
  },
  {
    id: "access",
    short: "受控接入",
    owner: "CyberField + WireGuard",
    part: "接入门闩",
    x: 25,
    title: "环境已经存在，还需要单独授予接入。",
    lead: "WireGuard 实施数据面连接。能登录平台，并不自动意味着能进入任何环境；CyberField 根据当前席位、活跃环境和有效租约决定接入。",
    flow: [
      "当前红席 / 活跃环境",
      "接入 lease",
      "WireGuard peer",
      "授权环境网段",
    ],
    facts: [
      [
        "角色边界",
        "红席获得环境接入并提交当前 generation 的 flag。蓝席和 Offensive 观察者读取授权观测，不获得环境接入或直接环境写权限。",
      ],
      [
        "环境切换",
        "事务更新参与者的活跃槽位、持久撤销旧 lease，并使旧接入包失效。数据面的 peer 注销由持久队列继续处理。",
      ],
      [
        "地址安全",
        "确认旧 peer 已注销之前，不复用地址。数据库里撤销授权和网络侧实际完成注销，是两个需要协调的事实。",
      ],
    ],
    invariant: "逻辑授权与网络接入分离；旧接入的撤销必须留下可重试的持久记录。",
    detail:
      "重置也经过这道门：持久申请 → 准入 / 必要审批 → 封锁旧接入 → journal 确认暂停且所有 peer 注销 → 原子提交新 generation、flags、历史和事件 → 新环境 ready。Adversarial 蓝席可申请重置，但必须由管理员审批。旧 flag 失效，同一 objective 跨 generation 只奖励一次。",
    source: ["architecture", "competition"],
  },
  {
    id: "source",
    short: "证据提交",
    owner: "Pinned Tetragon",
    part: "观测读头",
    x: 75,
    title: "观测先成为规范证据，再进入查询系统。",
    lead: "固定版本的 Tetragon 集成从受支持的观测源收集事件，完成环境归属判定，写入规范归档。它是 campaigns/observations 的唯一 writer。",
    flow: [
      "运行时事件",
      "Tetragon / 归属判定",
      "JSONL segment",
      "committed manifest",
    ],
    facts: [
      [
        "归属判定",
        "使用受验证的运行身份与 namespace 证据关联环境。已确认无关的 Docker 身份可在队列前过滤；不保存未分类的宿主载荷。",
      ],
      [
        "提交边界",
        "有序 JSONL、segment 与 manifest 确定可消费前缀。消费者只读已提交部分，不追读尚未提交的文件尾部。",
      ],
      [
        "健康与丢失",
        "readiness 依赖实际 perf reader 就绪及归档存储证据。传感器停机、溢出和提交前失败仍可能丢事件，需看实际 loss counters。",
      ],
    ],
    invariant:
      "交付语义从 source commit 开始；Loki 中有日志或系统显示健康，都不能证明观测无丢失。",
    detail:
      "观测与环境运行并行发生，图中的章节顺序只是阅读路线。生产源还检查专用归档盘、卷标识、可写性与容量；空间耗尽会停止写入并保留已有证据。宿主 Tetragon 观测不能自动等同于 VM 来宾内核的全量覆盖，VM 能力需要独立验证。",
    source: ["architecture", "operations"],
  },
  {
    id: "consumers",
    short: "消费与归档",
    owner: "只读消费者 + 授权网关",
    part: "归档抽屉",
    x: 125,
    title: "查询视图可以重建，规范证据必须保留。",
    lead: "Loki/Grafana 提供查询视图，规范导出直接基于已提交归档。在线检索、可续传导出、进程状态与维护压缩是不同消费者。",
    flow: ["committed archive", "只读消费者", "查询 / 进程视图 / 导出"],
    facts: [
      [
        "查询与权限",
        "蓝席或 Offensive 观察者使用精确 Assignment 授权的观测工作区。当前 Grafana 只对平台管理员开放，管理员仍受只读网关约束。",
      ],
      [
        "可靠续传",
        "每个导出 chunk 重新校验 Match、Assignment 与当前 generation。快照固定 manifest 前缀，以 segment / byte offset 续传；完整 checkpoint 才确认 chunk。",
      ],
      [
        "保全与派生",
        "Tetragon 封存关闭的段；可选 archive worker 校验后生成本地压缩副本，保留原始 JSONL。远端保全目前只有接口，本地源自动回收仍未启用。",
      ],
    ],
    invariant:
      "complete 表示整个快照已完整接收。缺失、截断或中断应报错，不能伪装成成功的空结果。",
    detail:
      "Loki 的消费游标独立持久化；进程消费者把状态与游标原子保存。比赛 archived 且清理完成后，管理员可生成含规范观测与比赛数据库快照的取证 ZIP。完整实例备份还须包含两个数据库、archive/ownership、消费者状态、Sysbox home 和服务身份。",
    source: ["architecture", "operations"],
  },
];

export const sources = {
  architecture: { label: "CyberField 架构", href: "../architecture.md" },
  competition: { label: "比赛模型", href: "../competition.md" },
  operations: { label: "运维与观测边界", href: "../operations.md" },
  sysboxContract: {
    label: "Sysbox 消费契约",
    href: "../../api/sysbox.v1.yaml",
  },
  compose: { label: "当前 Compose", href: "../../deploy/compose.yaml" },
  sysboxArchitecture: {
    label: "相邻 Sysbox 源码架构",
    href: "../../../sysbox/docs/architecture.md",
  },
};

export const versionNote = {
  title: "读图前，分清两个版本层面。",
  paragraphs: [
    "主图以 CyberField 48edb7b 的消费契约与 Compose 为基线：一个控制器、一个 Sysbox API，API/Agent 使用同一经验证的镜像。当前 Compose 仍给 Agent 宿主执行权限，并给 API 挂载 Docker socket。",
    "相邻 Sysbox ac14e01 的当前源码已走 API → 普通用户 Agent → host-supervisor → runtime/provider；Agent 负责通信，宿主服务持有执行权限。其架构文档还包含未完成的进一步重构目标。CyberField 的部署编排没有在这次源码重构中同步切换，不能据此推断现有实例已经采用新边界。",
  ],
};
