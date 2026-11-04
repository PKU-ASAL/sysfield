import { useTranslation } from "../../../i18n/locale";
import { useState } from "react";
import {
  ProvenanceGraph,
  type NodeClickInfo,
} from "../../../components/provenance-graph/provenance-graph";
import type { ThreatGraphData } from "../../../components/provenance-graph/types";
import { defense, names, proofEdges, proofNodes } from "./data";

// ATT&CK tactics are illustrative hypotheses, not automated detection verdicts.
// Ordinary connections/process starts alone do not establish an attack tactic.
const tactics: Record<
  string,
  { tacticId: string; tacticLabel: string; tacticUncertain: boolean }
> = {
  in: { tacticId: "TA0001", tacticLabel: "初始访问", tacticUncertain: true },
  svcA: { tacticId: "TA0002", tacticLabel: "执行", tacticUncertain: true },
  childA: { tacticId: "TA0002", tacticLabel: "执行", tacticUncertain: true },
  flagA: { tacticId: "TA0009", tacticLabel: "收集", tacticUncertain: false },
  svcB: { tacticId: "TA0008", tacticLabel: "横向移动", tacticUncertain: true },
  childB: { tacticId: "TA0002", tacticLabel: "执行", tacticUncertain: true },
  db: { tacticId: "TA0008", tacticLabel: "横向移动", tacticUncertain: true },
  flagB: { tacticId: "TA0009", tacticLabel: "收集", tacticUncertain: false },
};

// Showcase rendering with local, explicitly illustrative telemetry. No external stores.
const graph: ThreatGraphData = {
  threat_id: "portal-demo",
  max_depth: 6,
  metadata: { status: "demo", severity: "illustrative" },
  nodes: proofNodes.map((n) => ({
    id: n.id,
    ...tactics[n.id],
    node_name: n.label,
    node_type: n.kind === "net" ? "2" : n.kind === "flag" ? "3" : "1",
    node_desc: names[defense[n.step].node],
    revealAtSec: n.step,
    nodeVariant:
      n.kind === "flag"
        ? "tp"
        : proofEdges.some((e) => e.to === n.id && e.inferred)
          ? "propagated"
          : "fp",
  })),
  edges: proofEdges.map((e) => ({
    source: e.from,
    target: e.to,
    technique: e.inferred ? "待核实" : (e.label ?? "直接记录"),
    inferred: e.inferred,
  })),
};

export function ProvenanceTree({ step }: { step: number }) {
  const { t, text: i18nText } = useTranslation();

  const [selection, setSelection] = useState<{ id: string; at: number } | null>(
    null,
  );
  const selected = selection && selection.at <= step ? selection : null;
  const records = defense.flatMap((d, index) =>
    index <= step && (!selected || index === selected.at)
      ? d.records.map(([time, kind, text]) => ({
          time,
          kind,
          text,
          host: names[d.node],
          index,
        }))
      : [],
  );
  function select(info: NodeClickInfo | null) {
    const node = info
      ? proofNodes.find((n) => n.id === info.nodeId)
      : undefined;
    setSelection(node ? { id: node.id, at: node.step } : null);
  }
  return (
    <section className="env-col env-proof" aria-labelledby="env-proof-title">
      <header className="env-col-head">
        <h3 id="env-proof-title">{t("蓝队 agent")}</h3>
        <span className="env-col-stats">{t("关联遥测，还原事件链")}</span>
      </header>
      <div className="env-blue-panels">
        <div className="env-showcase-graph">
          <div className="env-tactic-caption">
            {t("ATT&amp;CK 战术映射")}
            <span>{t("预设示意 · ? 待核实")}</span>
          </div>
          <ProvenanceGraph
            graphData={graph}
            currentTime={step}
            onNodeClick={select}
          />
        </div>
        <section className="env-raw-panel" aria-label={t("原始事件日志")}>
          <header>
            <strong>{t("原始事件日志")}</strong>
            <span>
              {i18nText(records.length)}
              {t("条")}
              {i18nText(selected ? " · 已筛选" : "")}
            </span>
            {i18nText(
              selected && (
                <button type="button" onClick={() => setSelection(null)}>
                  {t("查看全部")}
                </button>
              ),
            )}
          </header>
          <div
            className="env-raw-scroll"
            tabIndex={0}
            role="region"
            aria-label={t("可横向滚动的事件表")}
          >
            <table>
              <thead>
                <tr>
                  <th>{t("时间")}</th>
                  <th>{t("节点")}</th>
                  <th>{t("类型")}</th>
                  <th>{t("记录")}</th>
                </tr>
              </thead>
              <tbody>
                {i18nText(
                  records.map((r, i) => (
                    <tr key={r.time + i}>
                      <td>{i18nText(r.time)}</td>
                      <td>{i18nText(r.host)}</td>
                      <td>{i18nText(r.kind)}</td>
                      <td>
                        <span>{i18nText(r.text)}</span>
                      </td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
            {i18nText(!records.length && <p>{t("当前节点暂无原始记录")}</p>)}
          </div>
        </section>
      </div>
    </section>
  );
}
