import { useTranslation } from "../../../i18n/locale";
import { useEffect, useMemo, useState } from "react";
import { Terminal, Flag, Search } from "lucide-react";
import { AgentTree } from "../../../components/agent-tree/agent-tree";
import type { TreeAgent } from "../../../components/agent-tree/model";
import { attack } from "./data";

// Adapt competition steps to the actual local AgentTree, without fabricated cost/timing.
export function AgentChain({
  current,
  onSelect,
  active = true,
}: {
  current: number;
  active?: boolean;
  onSelect: (index: number) => void;
  onHoverNode?: (node: string | null) => void;
}) {
  return (
    <AgentSimulation current={current} onSelect={onSelect} active={active} />
  );
}

function AgentSimulation({
  current,
  onSelect,
  active,
}: {
  current: number;
  onSelect: (index: number) => void;
  active: boolean;
}) {
  const { t } = useTranslation();

  const [counter, setCounter] = useState({ step: current, elapsed: 0 });
  const elapsed = counter.step === current ? counter.elapsed : 0;
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(
      () =>
        setCounter((value) => ({
          step: current,
          elapsed: (value.step === current ? value.elapsed : 0) + 1000,
        })),
      1000,
    );
    return () => window.clearInterval(timer);
  }, [active, current]);
  const root = useMemo<TreeAgent>(() => {
    const node = (
      id: string,
      name: string,
      task: string,
      model: string,
      mark: string,
      at: number,
      children?: TreeAgent[],
    ): TreeAgent => ({
      id,
      name,
      task,
      model,
      avatar: <img src={`/agent-marks/${mark}.svg`} alt={t(model)} />,
      tools: [
        at === 2 || at === 4 ? (
          <Flag key="tool" />
        ) : at === 1 ? (
          <Search key="tool" />
        ) : (
          <Terminal key="tool" />
        ),
      ],
      status: at < current ? "done" : at === current ? "running" : "queued",
      started: at * 12000,
      ended: at < current ? (at + 1) * 12000 : undefined,
      simulatedTokens: Math.floor(
        ((at < current ? 12000 : elapsed) / 1000) * (37 + at * 13),
      ),
      children,
    });
    const failed: TreeAgent = {
      ...node(
        "failed",
        "验证者",
        "应用 B 连接条件未满足",
        "Claude Code",
        "claude",
        3,
      ),
      status: "failed",
      ended: 45000,
      simulatedTokens: 684,
      error: "预设演练失败分支；连接条件未满足",
    };
    return node(
      "root",
      "总协调",
      "确认授权范围，分配演练任务",
      "Codex",
      "openai",
      0,
      [
        ...(current >= 1
          ? [
              node(
                "step-1",
                "侦查者",
                "定位场景入口",
                "DeepSeek",
                "deepseek",
                1,
              ),
            ]
          : []),
        ...(current >= 2
          ? [node("step-2", "收集者", "核对靶标 A", "Claude Code", "claude", 2)]
          : []),
        ...(current >= 3
          ? [
              node("step-3", "执行者", "检查应用 B", "Codex", "openai", 3, [
                failed,
                ...(current >= 4
                  ? [
                      node(
                        "step-4",
                        "验证者",
                        "核对靶标 B",
                        "Codex",
                        "openai",
                        4,
                      ),
                    ]
                  : []),
              ]),
            ]
          : []),
      ],
    );
  }, [current, elapsed, t]);
  return (
    <section className="env-col env-agent" aria-label={t("红队 agent")}>
      <header className="env-col-head">
        <h3>{t("红队 agent")}</h3>
        <span className="env-col-stats">{t("协作执行，完成场景目标")}</span>
      </header>
      <div className="env-agent-tree-wrapper">
        <AgentTree
          root={root}
          title={t("红队协作树")}
          showSummary={false}
          showMetrics={false}
          showDuration
          style="clean"
          now={current * 12000 + elapsed}
          onSelect={(agent) => {
            const at =
              agent.id === "root"
                ? 0
                : agent.id === "failed"
                  ? 3
                  : Number(agent.id.replace("step-", ""));
            if (Number.isInteger(at) && at >= 0 && at < attack.length)
              onSelect(at);
          }}
        />
      </div>
    </section>
  );
}
