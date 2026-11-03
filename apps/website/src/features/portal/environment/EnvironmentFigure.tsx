import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { Pause, Play } from "lucide-react";
import topology from "./topology.svg?raw";
import { AgentChain } from "./AgentChain";
import { NodeNote, type NoteContent } from "./NodeNote";
import { ProvenanceTree } from "./ProvenanceTree";
import {
  attack,
  defense,
  flagStep,
  flows,
  names,
  objectives,
  VIEW_BOX,
  zones,
  type Side,
} from "./data";
import "./environment.css";

const DWELL = 3200;
const SUMMARY_DWELL = 4800;
const VB = { x: 40, y: -44, w: 540, h: 320 };

type Point = [number, number];
type Anchor = { top: Point; bottom: Point; ground: Point };
type Anchors = Record<string, Anchor>;

const pad = (value: number) => String(value).padStart(2, "0");
const pctX = (x: number) => ((x - VB.x) / VB.w) * 100;
const pctY = (y: number) => ((y - VB.y) / VB.h) * 100;

function useReducedMotion() {
  const [reduced, setReduced] = useState(
    () => matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  useEffect(() => {
    const query = matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setReduced(query.matches);
    query.addEventListener("change", update);
    return () => query.removeEventListener("change", update);
  }, []);
  return reduced;
}

function nodeFrom(target: EventTarget | null): SVGGElement | null {
  return target instanceof Element
    ? target.closest<SVGGElement>("[data-node]")
    : null;
}

function buildNote(id: string, steps: Record<Side, number>): NoteContent {
  const attackIndex = attack.findIndex((step) => step.node === id);
  const defenseIndex = defense.findIndex((step) => step.node === id);
  const a = attack[attackIndex];
  const d = defense[defenseIndex];
  let red = "不在本次演练路径中";
  if (a)
    red =
      "步骤 " +
      pad(attackIndex + 1) +
      " · " +
      a.tactic +
      " · " +
      a.title +
      "：工具 " +
      a.act +
      " → " +
      a.result;
  let blue = "不在本次演练路径中，没有遥测";
  if (id === "entry") blue = "不在观测范围：起点只能从后续记录反推";
  else if (id === "sensor") blue = "只读观测：汇聚各设备的进程与网络记录";
  else if (id === "switch") blue = "不产生独立事件，只承载网络流量";
  else if (d)
    blue =
      defenseIndex > steps.defense
        ? "尚未观测到该节点的记录"
        : d.time +
          " · " +
          d.title +
          "：" +
          d.records[0][2] +
          "（" +
          d.status +
          "）";
  const objective = objectives.find((item) => item.node === id);
  const at = objective ? flagStep(objective.id) : -1;
  return {
    node: id,
    zone: zones[id] ?? "",
    title: names[id],
    red,
    blue,
    flag: objective
      ? {
          id: objective.id,
          taken: at >= 0 && at <= steps.attack,
          where: names[id],
        }
      : undefined,
  };
}

export function EnvironmentFigure() {
  const [view, setView] = useState<Side>("attack");
  const [steps, setSteps] = useState<Record<Side, number>>({
    attack: 0,
    defense: 0,
  });
  const [selected, setSelected] = useState(attack[0].node);
  const [note, setNote] = useState<string | null>(null);
  const [tip, setTip] = useState<string | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);
  const [anchors, setAnchors] = useState<Anchors>({});
  const [mapBox, setMapBox] = useState({ w: 0, h: 0 });
  const [visible, setVisible] = useState(false);
  const [pageHidden, setPageHidden] = useState(false);
  const reduced = useReducedMotion();
  const [paused, setPaused] = useState<boolean | null>(null);
  const playbackPaused = paused ?? reduced;
  const figureRef = useRef<HTMLElement>(null);
  const mapRef = useRef<HTMLDivElement>(null);

  const stepsOf = view === "attack" ? attack : defense;
  const index = steps[view];
  const current = stepsOf[index];
  const routeSteps: { node: string; route?: string; inferred?: boolean }[] =
    stepsOf;
  const tipId = hovered ?? tip;

  const measure = useCallback(() => {
    const svg =
      mapRef.current?.querySelector<SVGSVGElement>(".env-topology svg");
    if (!svg) return;
    const next: Anchors = {};
    svg.querySelectorAll<SVGGElement>("[data-node]").forEach((node) => {
      const id = node.dataset.node;
      if (!id) return;
      const box = node.getBBox();
      let ground: Point = [box.x + box.width / 2, box.y + box.height];
      const halo = node.querySelector<SVGPolygonElement>(".node-halo");
      const points = halo
        ?.getAttribute("points")
        ?.trim()
        .split(/\s+/)
        .map((pair) => pair.split(",").map(Number) as Point);
      if (points?.length) {
        ground = [
          points.reduce((sum, point) => sum + point[0], 0) / points.length,
          points.reduce((sum, point) => sum + point[1], 0) / points.length,
        ];
      }
      next[id] = {
        top: [box.x + box.width / 2, box.y],
        bottom: [box.x + box.width / 2, box.y + box.height],
        ground,
      };
    });
    setAnchors(next);
  }, []);

  useEffect(() => {
    measure();
    const svg =
      mapRef.current?.querySelector<SVGSVGElement>(".env-topology svg");
    if (!svg) return;
    const observer = new ResizeObserver(measure);
    observer.observe(svg);
    return () => observer.disconnect();
  }, [measure]);

  useEffect(() => {
    const element = mapRef.current;
    if (!element) return;
    const observer = new ResizeObserver(([entry]) =>
      setMapBox({ w: entry.contentRect.width, h: entry.contentRect.height }),
    );
    observer.observe(element);
    setMapBox({ w: element.clientWidth, h: element.clientHeight });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const svg =
      mapRef.current?.querySelector<SVGSVGElement>(".env-topology svg");
    if (!svg) return;
    const stepsNow = view === "attack" ? attack : defense;
    svg.querySelectorAll<SVGGElement>("[data-node]").forEach((node) => {
      const id = node.dataset.node ?? "";
      const at = stepsNow.findIndex((step) => step.node === id);
      node.classList.toggle(
        "is-visited",
        (at >= 0 && at <= steps[view]) ||
          (view === "defense" && id === "sensor"),
      );
      node.classList.toggle("is-upcoming", at > steps[view]);
      node.classList.toggle("is-selected", id === selected);
      node.setAttribute("aria-pressed", String(id === selected));
    });
  }, [view, steps, selected]);

  useEffect(() => {
    const element = figureRef.current;
    if (!element) return;
    const observer = new IntersectionObserver(([entry]) =>
      setVisible(entry.isIntersecting),
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const update = () => setPageHidden(document.hidden);
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);

  useEffect(() => {
    if (!note) return;
    const dismiss = (event: MouseEvent) => {
      const target = event.target instanceof Element ? event.target : null;
      if (target?.closest(".env-note") || target?.closest("[data-node]"))
        return;
      setNote(null);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") setNote(null);
    };
    document.addEventListener("click", dismiss);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("click", dismiss);
      document.removeEventListener("keydown", escape);
    };
  }, [note]);

  const go = useCallback((side: Side, target: number) => {
    const list = side === "attack" ? attack : defense;
    const at = Math.max(0, Math.min(list.length - 1, target));
    setView(side);
    setSteps((previous) => {
      const next = { ...previous, [side]: at };
      const otherList = side === "attack" ? defense : attack;
      const twin = otherList.findIndex((step) => step.node === list[at].node);
      if (twin >= 0) next[side === "attack" ? "defense" : "attack"] = twin;
      return next;
    });
    setSelected(list[at].node);
    setNote(null);
  }, []);

  const switchView = useCallback(
    (next: Side) => {
      if (next === view) return;
      const list = view === "attack" ? attack : defense;
      const node = list[steps[view]].node;
      const otherList = next === "attack" ? attack : defense;
      const twin = otherList.findIndex((step) => step.node === node);
      const at =
        twin >= 0 ? twin : next === "attack" ? otherList.length - 1 : 0;
      setView(next);
      setSteps((previous) => ({ ...previous, [next]: at }));
      setSelected(otherList[at].node);
      setNote(null);
    },
    [view, steps],
  );

  useEffect(() => {
    if (playbackPaused || !visible || pageHidden || note) return;
    const list = view === "attack" ? attack : defense;
    const isSummary = view === "defense" && defense[steps.defense].summary;
    const dwell = isSummary ? SUMMARY_DWELL : DWELL;
    const timer = window.setTimeout(() => {
      if (steps[view] < list.length - 1) {
        go(view, steps[view] + 1);
        return;
      }
      const next: Side = view === "attack" ? "defense" : "attack";
      const nextList = next === "attack" ? attack : defense;
      setView(next);
      setSteps({
        attack: next === "attack" ? 0 : attack.length - 1,
        defense: next === "defense" ? 0 : defense.length - 1,
      });
      setSelected(nextList[0].node);
      setNote(null);
    }, dwell);
    return () => window.clearTimeout(timer);
  }, [playbackPaused, visible, pageHidden, note, view, steps, go]);

  const openNote = useCallback((id: string) => {
    setSelected(id);
    setNote(id);
    setTip(null);
  }, []);

  const noteContent = useMemo(
    () => (note ? buildNote(note, steps) : null),
    [note, steps],
  );
  const noteStyle = useMemo<CSSProperties | undefined>(() => {
    const anchor = note ? anchors[note] : undefined;
    if (!anchor || !noteContent || !mapBox.w) return undefined;
    const x = (pctX(anchor.top[0]) / 100) * mapBox.w;
    const y = (pctY(anchor.top[1]) / 100) * mapBox.h;
    const width = Math.min(300, mapBox.w - 16);
    const left = Math.min(
      Math.max(x - width / 2, 8),
      Math.max(8, mapBox.w - width - 8),
    );
    if (y > 180)
      return { left, width, top: y - 12, transform: "translateY(-100%)" };
    return {
      left,
      width,
      top: (pctY(anchor.bottom[1]) / 100) * mapBox.h + 12,
    };
  }, [note, anchors, mapBox, noteContent]);

  function onMapClick(event: ReactMouseEvent) {
    const node = nodeFrom(event.target);
    if (node?.dataset.node) openNote(node.dataset.node);
  }

  function onMapKeyDown(event: ReactKeyboardEvent) {
    if (event.key !== "Enter" && event.key !== " ") return;
    const node = nodeFrom(event.target);
    if (!node?.dataset.node) return;
    event.preventDefault();
    openNote(node.dataset.node);
  }

  function onMapOver(event: ReactPointerEvent) {
    const node = nodeFrom(event.target);
    if (node?.dataset.node) setTip(node.dataset.node);
  }

  function onMapOut(event: ReactPointerEvent) {
    const node = nodeFrom(event.target);
    if (!node) return;
    if (nodeFrom(event.relatedTarget) !== node) setTip(null);
  }

  const flagCaptured = (id: string) => {
    const at = flagStep(id);
    return at >= 0 && at <= steps.attack;
  };

  return (
    <section
      className="env-figure"
      data-mode={view}
      aria-label="红蓝双视角演练"
      ref={figureRef}
    >
      <header className="env-toolbar">
        <div className="env-views" role="group" aria-label="回放视角">
          <button
            type="button"
            className="env-view"
            data-view="attack"
            aria-pressed={view === "attack"}
            onClick={() => switchView("attack")}
          >
            攻击视角
          </button>
          <button
            type="button"
            className="env-view"
            data-view="defense"
            aria-pressed={view === "defense"}
            onClick={() => switchView("defense")}
          >
            防御视角
          </button>
        </div>
      </header>
      <div className={"env-board env-board-" + view}>
        {view === "attack" ? (
          <AgentChain
            current={steps.attack}
            active={visible && !pageHidden && !note && !playbackPaused}
            onSelect={(at) => go("attack", at)}
            onHoverNode={setHovered}
          />
        ) : null}
        <section className="env-col env-range" aria-label="环境靶场">
          <div className="env-map">
            <div
              className="env-canvas"
              ref={mapRef}
              onClick={onMapClick}
              onKeyDown={onMapKeyDown}
              onPointerOver={onMapOver}
              onPointerOut={onMapOut}
            >
              <div
                className="env-topology"
                dangerouslySetInnerHTML={{ __html: topology }}
              />
              <svg
                className="env-overlay"
                viewBox={VIEW_BOX}
                aria-hidden="true"
              >
                {routeSteps.map((step, at) => {
                  if (at > index || !step.route) return null;
                  const newSegment = at === index;
                  return (
                    <path
                      key={view + "-" + step.node}
                      d={step.route}
                      pathLength={step.inferred ? undefined : 1}
                      className={
                        "env-route" +
                        (step.inferred ? " is-inferred" : "") +
                        (newSegment ? " is-new" : "")
                      }
                    />
                  );
                })}
                {view === "defense"
                  ? defense.map((step, at) =>
                      at <= index && flows[step.node] ? (
                        <path
                          key={"flow-" + step.node}
                          d={flows[step.node]}
                          className="env-flow"
                        />
                      ) : null,
                    )
                  : null}
                {view === "attack"
                  ? objectives.map((objective) => (
                      <g
                        key={objective.id}
                        className={
                          "env-roof-flag" +
                          (flagCaptured(objective.id) ? " is-captured" : "")
                        }
                      >
                        <path
                          className="env-flag-pole"
                          d={`M ${objective.roof[0]} ${objective.roof[1]} V ${objective.roof[1] - 15}`}
                        />
                        <path
                          className="env-flag-cloth"
                          d={`M ${objective.roof[0]} ${objective.roof[1] - 14.5} L ${objective.roof[0] + 10} ${objective.roof[1] - 11.5} L ${objective.roof[0]} ${objective.roof[1] - 8.5} Z`}
                        />
                      </g>
                    ))
                  : null}
                {anchors[selected] ? (
                  <circle
                    className="env-ripple"
                    cx={anchors[selected].ground[0]}
                    cy={anchors[selected].ground[1]}
                    r={16}
                  />
                ) : null}
              </svg>
              {stepsOf.map((step, at) =>
                anchors[step.node] ? (
                  <button
                    key={step.node}
                    type="button"
                    className={
                      "env-marker " +
                      (at < index
                        ? "is-done"
                        : at === index
                          ? "is-current"
                          : "is-upcoming")
                    }
                    style={{
                      left: pctX(anchors[step.node].top[0]) + "%",
                      top: pctY(anchors[step.node].top[1]) + "%",
                    }}
                    aria-label={"定位到步骤 " + pad(at + 1) + "：" + step.title}
                    onClick={() => go(view, at)}
                  >
                    <b>{pad(at + 1)}</b>
                    <span className="env-marker-text">{step.title}</span>
                  </button>
                ) : null,
              )}
              {tipId && anchors[tipId] ? (
                <span
                  className="env-tip"
                  style={{
                    left: pctX(anchors[tipId].bottom[0]) + "%",
                    top: pctY(anchors[tipId].bottom[1]) + "%",
                  }}
                >
                  {names[tipId]}
                </span>
              ) : null}
              {noteContent && noteStyle ? (
                <NodeNote
                  note={noteContent}
                  style={noteStyle}
                  onClose={() => setNote(null)}
                />
              ) : null}
            </div>
          </div>
          <p
            className="env-legend"
            aria-label={view === "attack" ? "红队图例" : "蓝队图例"}
          >
            {view === "attack" ? (
              <>
                <span>
                  <svg
                    className="env-legend-flag"
                    width="14"
                    height="18"
                    viewBox="0 0 14 18"
                    aria-hidden="true"
                  >
                    <path
                      d="M 2 17 V 2"
                      fill="none"
                      stroke="#4d4640"
                      strokeWidth="1.1"
                      strokeLinecap="round"
                    />
                    <path
                      d="M 2 2.5 L 12 5.5 L 2 8.5 Z"
                      fill="var(--red)"
                      stroke="var(--red)"
                      strokeWidth="0.8"
                      strokeLinejoin="round"
                    />
                  </svg>
                  靶标
                </span>
                <span>
                  <i className="env-line" />
                  行动路径
                </span>
              </>
            ) : (
              <>
                <span>
                  <i className="env-line is-telemetry" />
                  遥测汇聚
                </span>
                <span>
                  <i className="env-line" />
                  直接关联
                </span>
                <span>
                  <i className="env-line is-inferred" />
                  待核实关联
                </span>
              </>
            )}
          </p>
          <div
            className="env-nav"
            data-step={index + 1}
            data-view={view}
            aria-label="场景播放控制"
          >
            <button
              type="button"
              className="env-nav-btn"
              aria-label="上一步"
              disabled={index === 0}
              onClick={() => go(view, index - 1)}
            >
              ‹
            </button>
            <button
              type="button"
              className="env-nav-btn env-play-toggle"
              aria-label={playbackPaused ? "继续演示" : "暂停演示"}
              title={playbackPaused ? "继续演示" : "暂停演示"}
              onClick={() => setPaused(!playbackPaused)}
            >
              {playbackPaused ? (
                <Play size={14} aria-hidden="true" />
              ) : (
                <Pause size={14} aria-hidden="true" />
              )}
            </button>
            <button
              type="button"
              className="env-nav-btn"
              aria-label="下一步"
              disabled={index === stepsOf.length - 1}
              onClick={() => go(view, index + 1)}
            >
              ›
            </button>
          </div>
        </section>
        {view === "defense" ? <ProvenanceTree step={steps.defense} /> : null}
      </div>
      <p className="env-sr" aria-live="polite">
        {names[selected]}，{current.title}
      </p>
    </section>
  );
}
