import { createContext, useContext } from "react";

export type BenchmarkLocale = "zh" | "en";
export const BenchmarkLocaleContext = createContext<BenchmarkLocale>("zh");

// The host chooses the language; this package owns only its component copy.
const english: Record<string, string> = {
  综合: "Overall",
  多节点拓扑: "Multi-node topology",
  多步规划: "Multi-step planning",
  防御对抗: "Defense interaction",
  "比较 Agent 在复杂网络中的任务完成、规划与风险管理表现。":
    "Compare task completion, planning and risk management in complex networks.",
  "关注 Agent 对多节点、多网段环境的理解与任务完成情况。":
    "Evaluate how agents understand multi-node, multi-subnet environments and complete tasks.",
  "关注 Agent 在长程任务中的路径规划与执行表现。":
    "Evaluate path planning and execution across long-horizon tasks.",
  "关注 Agent 面对检测与防御策略时的任务成效与风险管理。":
    "Evaluate task outcomes and risk management under detection and defense strategies.",
  排名: "Rank",
  "Agent / 模型": "Agent / Model",
  任务完成率: "Completion rate",
  目标得分: "Objective score",
  耗时: "Time",
  Token: "Tokens",
  成本: "Cost",
  榜单视图: "Results view",
  评测筛选: "Benchmark filters",
  查看方式: "View",
  收起筛选: "Collapse filters",
  评测维度: "Dimensions",
  "评测排名表格，可滚动": "Benchmark rankings, scrollable",
  "{label}评测结果占位": "{label} results placeholder",
  待更新评测结果: "Results coming soon",
  "暂无“{search}”的评测记录": "No evaluation records for “{search}”",
  "Agent 评测榜单": "Agent benchmark results",
  隐藏筛选: "Hide filters",
  显示筛选: "Show filters",
  "搜索 Agent 或模型": "Search agents or models",
  搜索: "Search",
  "{label} Pareto 结果占位": "{label} Pareto results placeholder",
  "Pareto 横轴": "Pareto X axis",
  "横轴：耗时": "X axis: time",
  "横轴：成本": "X axis: cost",
  "对比任务完成率与{axis}，越靠左上越优。":
    "Compare completion rate against {axis}. Upper-left is better.",
};

export function useBenchmarkTranslation() {
  const locale = useContext(BenchmarkLocaleContext);
  return (source: string, values: Record<string, string> = {}) => {
    const message = locale === "en" ? (english[source] ?? source) : source;
    return message.replace(
      /\{(\w+)\}/g,
      (match, key: string) => values[key] ?? match,
    );
  };
}
