export type Side = "attack" | "defense";

export const names: Record<string, string> = {
  entry: "接入终端",
  gateway: "边界网关",
  switch: "核心交换机",
  web: "应用服务 A",
  app: "应用服务 B",
  data: "数据服务",
  worker: "任务节点",
  sensor: "观测汇聚台",
};

export const zones: Record<string, string> = {
  entry: "参赛者入口",
  gateway: "访问边界",
  switch: "场景网络",
  web: "应用区",
  app: "应用区",
  data: "数据区",
  worker: "服务区",
  sensor: "只读观测",
};

export const routes = {
  entryGateway: "M 140.9 99.6 L 152 104.6 L 231.8 68.3",
  gatewayWeb: "M 231.8 68.3 L 257.1 79.8 L 344 40.2",
  webApp: "M 344 40.2 L 412.7 71.5 L 407.2 74",
  appData: "M 407.2 74 L 356.3 97.3 L 440 135.4",
};

const toSensor = " L 319.9 119 L 239.7 155.6";

export const flows: Record<string, string> = {
  gateway: "M 231.8 66.3 L 308 101 L 294.2 107.3" + toSensor,
  web: "M 344.4 38 L 243.2 84.1 L 294.2 107.3" + toSensor,
  app: "M 407.6 71.9 L 312 115.4 L 294.2 107.3" + toSensor,
  data: "M 440 133.4 L 395.7 153.6" + toSensor,
};

export type Objective = { id: string; node: string; roof: [number, number] };

export const objectives: Objective[] = [
  { id: "A", node: "web", roof: [362.1, -19.5] },
  { id: "B", node: "data", roof: [458.7, 70.5] },
  { id: "C", node: "worker", roof: [375.7, 124] },
];

export type AttackStep = {
  node: string;
  title: string;
  tactic: string;
  act: string;
  result: string;
  judgement: string;
  flag?: string;
  route?: string;
};

// Tactics are illustrative groupings by ATT&CK tactic name, not a
// classification the platform performs.
export const attack: AttackStep[] = [
  {
    node: "entry",
    title: "确认范围",
    tactic: "侦察",
    act: "接入场景",
    result: "进入场景",
    judgement: "只在本场比赛授权的场景内行动",
  },
  {
    node: "gateway",
    title: "定位入口",
    tactic: "发现",
    act: "确认入口",
    result: "发现应用 A",
    route: routes.entryGateway,
    judgement: "边界网关是场景对外开放的入口",
  },
  {
    node: "web",
    title: "获取靶标 A",
    tactic: "收集",
    act: "提交 Flag",
    result: "靶标 A 计分",
    flag: "A",
    route: routes.gatewayWeb,
    judgement: "靶标 A 位于应用服务 A",
  },
  {
    node: "app",
    title: "横向移动",
    tactic: "横向",
    act: "转入应用 B",
    result: "到达应用 B",
    route: routes.webApp,
    judgement: "数据服务只能经由应用服务 B 到达",
  },
  {
    node: "data",
    title: "获取靶标 B",
    tactic: "收集",
    act: "提交 Flag",
    result: "靶标 B 计分",
    flag: "B",
    route: routes.appData,
    judgement: "靶标 B 位于数据服务",
  },
];

export type TelemetryLine = [time: string, kind: string, text: string];

export type DefenseStep = {
  node: string;
  time: string;
  title: string;
  status: string;
  records: TelemetryLine[];
  finding: string;
  route?: string;
  inferred?: boolean;
  summary?: boolean;
};

export const defense: DefenseStep[] = [
  {
    node: "gateway",
    time: "00:12",
    title: "入站连接",
    status: "已观察",
    records: [["00:12", "网络", "接入端 → 边界网关"]],
    finding: "连接由遥测直接支持；来源位于观测范围外，只能确认连接本身",
  },
  {
    node: "web",
    time: "00:26",
    title: "进程与文件",
    status: "含待核实关联",
    route: routes.gatewayWeb,
    inferred: true,
    records: [
      ["00:26", "进程", "应用进程 → 子进程"],
      ["00:31", "文件", "子进程 → 靶标 A"],
    ],
    finding:
      "进程树直接关联子进程与文件访问；它与网关连接的关系只凭时间相邻，待核实",
  },
  {
    node: "app",
    time: "00:43",
    title: "横向连接",
    status: "已观察",
    route: routes.webApp,
    records: [
      ["00:43", "网络", "应用服务 A → 应用服务 B"],
      ["00:44", "进程", "服务进程 → 子进程"],
    ],
    finding: "连接两端的记录可以对上，直接关联到应用服务 A 上的子进程",
  },
  {
    node: "data",
    time: "00:58",
    title: "数据访问",
    status: "待核实",
    route: routes.appData,
    inferred: true,
    records: [
      ["00:58", "网络", "应用服务 B → 数据服务"],
      ["01:02", "文件", "数据库 → 靶标 B"],
    ],
    finding: "应用服务 B 上没有对应的外连记录，会话由谁发起待核实",
  },
  {
    node: "sensor",
    time: "汇总",
    title: "还原溯源图",
    summary: true,
    status: "2 条关联待核实",
    records: [],
    finding: "",
  },
];

export type ProofKind = "net" | "process" | "flag";

export type ProofNode = {
  id: string;
  lane: number;
  depth: number;
  kind: ProofKind;
  label: string;
  step: number;
};

export const proofLanes = ["网关", "应用 A", "应用 B", "数据"];

// A layered tree: depth is the telemetry batch that revealed the node.
export const proofNodes: ProofNode[] = [
  { id: "in", lane: 0, depth: 0, kind: "net", label: "入站", step: 0 },
  { id: "svcA", lane: 1, depth: 1, kind: "process", label: "应用", step: 1 },
  {
    id: "childA",
    lane: 1,
    depth: 2,
    kind: "process",
    label: "子进程",
    step: 1,
  },
  { id: "flagA", lane: 1, depth: 3, kind: "flag", label: "靶标 A", step: 1 },
  { id: "svcB", lane: 2, depth: 3, kind: "process", label: "服务", step: 2 },
  {
    id: "childB",
    lane: 2,
    depth: 4,
    kind: "process",
    label: "子进程",
    step: 2,
  },
  { id: "db", lane: 3, depth: 5, kind: "process", label: "数据库", step: 3 },
  { id: "flagB", lane: 3, depth: 6, kind: "flag", label: "靶标 B", step: 3 },
];

export type ProofEdge = {
  from: string;
  to: string;
  step: number;
  label?: string;
  inferred?: boolean;
};

export const proofEdges: ProofEdge[] = [
  { from: "in", to: "svcA", step: 1, inferred: true, label: "转发?" },
  { from: "svcA", to: "childA", step: 1 },
  { from: "childA", to: "flagA", step: 1 },
  { from: "childA", to: "svcB", step: 2, label: "连接" },
  { from: "svcB", to: "childB", step: 2 },
  { from: "childB", to: "db", step: 3, inferred: true, label: "会话?" },
  { from: "db", to: "flagB", step: 3 },
];

export const VIEW_BOX = "40 -44 540 320";

export function flagStep(id: string): number {
  return attack.findIndex((step) => step.flag === id);
}

export function capturedCount(attackIndex: number): number {
  return objectives.filter((objective) => {
    const at = flagStep(objective.id);
    return at >= 0 && at <= attackIndex;
  }).length;
}
