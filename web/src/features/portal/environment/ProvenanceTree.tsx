import { useEffect, useMemo, useRef, useState } from "react";
import { Flag } from "lucide-react";
import { defense, names, proofEdges, proofLanes, proofNodes } from "./data";

const ROW = 34;
const HEAD = 22;
const PILL = 22;

const kindLabel = { net: "网络连接", process: "进程", flag: "靶标" };

export function ProvenanceTree({
  step,
  onSelect,
}: {
  step: number;
  onSelect: (index: number) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const observer = new ResizeObserver(([entry]) =>
      setWidth(entry.contentRect.width),
    );
    observer.observe(el);
    setWidth(el.clientWidth);
    return () => observer.disconnect();
  }, []);

  const layout = useMemo(() => {
    const laneX = (lane: number) => ((lane + 0.5) / proofLanes.length) * width;
    const rowY = (depth: number) => HEAD + depth * ROW + ROW / 2;
    const pos = Object.fromEntries(
      proofNodes.map((node) => [
        node.id,
        [laneX(node.lane), rowY(node.depth)] as [number, number],
      ]),
    );
    const height = HEAD + 7 * ROW + 14;
    const pillW = Math.max(46, Math.min(width / proofLanes.length - 8, 74));
    return { pos, height, pillW, laneX };
  }, [width]);

  const activeLane = proofNodes.find((n) => n.step === step && step < 4);
  const shownEdges = proofEdges.filter((edge) => edge.step <= step);
  const shownNodes = proofNodes.filter((node) => node.step <= step);
  const inferred = shownEdges.filter((edge) => edge.inferred).length;

  return (
    <section className="env-col env-proof" aria-labelledby="env-proof-title">
      <header className="env-col-head">
        <h3 id="env-proof-title">溯源图</h3>
        <span className="env-col-stats">
          实体 {shownNodes.length} · 关系 {shownEdges.length}
          {inferred ? " · 待核实 " + inferred : ""}
        </span>
      </header>
      <div
        className="env-proof-canvas"
        ref={ref}
        style={{ height: layout.height, minWidth: 0 }}
      >
        {proofLanes.map((label, lane) => (
          <span
            key={label}
            className={
              "env-proof-lane" + (activeLane?.lane === lane ? " is-active" : "")
            }
            style={{ left: layout.laneX(lane) }}
          >
            {label}
          </span>
        ))}
        <svg
          className="env-proof-edges"
          width={width}
          height={layout.height}
          aria-hidden="true"
        >
          {proofEdges.map((edge) => {
            const [x1, y1] = layout.pos[edge.from];
            const [x2, y2] = layout.pos[edge.to];
            const start = y1 + PILL / 2;
            const end = y2 - PILL / 2;
            const mid = start + (end - start) / 2;
            const d = `M ${x1} ${start} C ${x1} ${mid}, ${x2} ${mid}, ${x2} ${end}`;
            /*
             * A dashed edge cannot use the pathLength draw animation, so the
             * unverified links fade in instead.
             */
            return (
              <path
                key={edge.from + "-" + edge.to}
                d={d}
                pathLength={edge.inferred ? undefined : 1}
                className={
                  "env-edge" +
                  (edge.inferred ? " is-inferred" : "") +
                  (edge.step === step ? " is-new" : "")
                }
                style={{ display: edge.step <= step ? undefined : "none" }}
              />
            );
          })}
        </svg>
        {proofEdges.map((edge) => {
          if (!edge.label || edge.step > step) return null;
          const [x1, y1] = layout.pos[edge.from];
          const [x2, y2] = layout.pos[edge.to];
          return (
            <span
              key={edge.from + "-label"}
              className="env-edge-label"
              style={{
                left: (x1 + x2) / 2 + 6,
                top: (y1 + y2) / 2 - 7,
              }}
            >
              {edge.label}
            </span>
          );
        })}
        {proofNodes.map((node) => {
          const [x, y] = layout.pos[node.id];
          return (
            <button
              key={node.id}
              type="button"
              className={
                "env-pill is-" +
                node.kind +
                (node.step === step && step < 4 ? " is-current" : "")
              }
              hidden={node.step > step}
              style={{
                left: x,
                top: y,
                width: layout.pillW,
              }}
              aria-label={[
                node.label,
                names[defense[node.step].node],
                kindLabel[node.kind],
                "步骤 " + String(node.step + 1).padStart(2, "0"),
              ].join(" · ")}
              onClick={() => onSelect(node.step)}
            >
              {node.kind === "flag" ? (
                <Flag size={10} aria-hidden="true" />
              ) : (
                <span className="env-kind" aria-hidden="true" />
              )}
              {node.label}
            </button>
          );
        })}
        <p className="env-proof-summary" hidden={step < defense.length - 1}>
          还原：{proofNodes.length} 个实体 · {proofEdges.length} 条关系 ·{" "}
          {proofEdges.filter((edge) => edge.inferred).length} 条待核实
        </p>
      </div>
    </section>
  );
}
