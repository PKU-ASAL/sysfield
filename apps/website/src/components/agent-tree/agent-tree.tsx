import { useTranslation } from "../../i18n/locale";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
  type KeyboardEventHandler,
} from "react";
import {
  AnimatePresence,
  motion,
  MotionConfig,
  useReducedMotion,
  useIsPresent,
} from "motion/react";
import * as Popover from "@radix-ui/react-popover";
import {
  CheckIcon,
  ChevronDownIcon,
  ClockIcon,
  ExclamationTriangleIcon,
  ReloadIcon,
  StarIcon,
  StopIcon,
} from "@radix-ui/react-icons";
import {
  duration,
  flatten,
  labels,
  summarize,
  type AgentStatus,
  type AgentTreeProps,
  type TreeAgent,
} from "./model";
import "./agent-tree.css";
import sparkUrl from "./assets/spark.svg?url";
const dollars = (amount: number) => `$${amount.toFixed(2)}`;
function StatusIcon({ status }: { status: AgentStatus }) {
  if (status === "running")
    return (
      <svg
        className="agt-spin"
        width="12"
        height="12"
        viewBox="0 0 24 24"
        fill="none"
        aria-hidden="true"
      >
        <circle
          cx="12"
          cy="12"
          r="8.5"
          stroke="currentColor"
          strokeOpacity=".25"
          strokeWidth="2.5"
        />
        <path
          d="M12 3.5A8.5 8.5 0 0 1 20.5 12"
          stroke="currentColor"
          strokeLinecap="round"
          strokeWidth="2.5"
        />
      </svg>
    );
  const Icon = {
    running: ReloadIcon,
    done: CheckIcon,
    waiting: ClockIcon,
    failed: ExclamationTriangleIcon,
    queued: ClockIcon,
    stopped: StopIcon,
  }[status];
  return <Icon aria-hidden />;
}
function GrowingCard({
  children,
  cardRef,
  className,
  tabIndex,
  onClick,
  onKeyDown,
  delay,
  exitDelay,
}: {
  children: ReactNode;
  cardRef: (el: HTMLDivElement | null) => void;
  className: string;
  tabIndex?: number;
  onClick: () => void;
  onKeyDown: KeyboardEventHandler<HTMLDivElement>;
  delay: number;
  exitDelay: number;
}) {
  const { text: i18nText } = useTranslation();

  const present = useIsPresent();
  const reduced = useReducedMotion();
  return (
    <motion.div
      layout="position"
      ref={cardRef}
      className={`${className} ${present ? "agt-card-enter" : "agt-card-exit"}`}
      style={
        {
          "--agt-enter-delay": `${reduced ? 0 : delay}s`,
          "--agt-exit-delay": `${reduced ? 0 : exitDelay}s`,
        } as CSSProperties
      }
      initial={false}
      exit={{
        opacity: 0,
        transition: { duration: reduced ? 0 : 0.22 + exitDelay },
      }}
      transition={{
        layout: { duration: reduced ? 0 : 0.48, ease: [0.32, 0.72, 0.24, 1] },
      }}
      tabIndex={tabIndex}
      onClick={onClick}
      onKeyDown={onKeyDown}
    >
      {i18nText(children)}
    </motion.div>
  );
}
export function AgentTree({
  root,
  collapsed,
  defaultCollapsed = [],
  onCollapsedChange,
  onResolve,
  onSelect,
  now,
  formatCost = dollars,
  title = "Agents",
  showMetrics = true,
  showSummary = true,
  showDuration = false,
  style = "clean",
  className = "",
}: AgentTreeProps) {
  const { t, text: i18nText } = useTranslation();

  const [localCollapsed, setLocalCollapsed] = useState(defaultCollapsed);
  const folded = collapsed ?? localCollapsed;
  const [clock, setClock] = useState(Date.now);
  const descriptionId = useId();
  const returnFocus = useRef<HTMLElement | null>(null);
  const anchor = useRef<HTMLElement | null>(null);
  const openAgent = (id: string) => {
    returnFocus.current = document.activeElement as HTMLElement;
    anchor.current =
      returnFocus.current.closest<HTMLElement>(".agt-summary") ??
      returnFocus.current;
    setActiveId(id);
  };
  const [activeId, setActiveId] = useState<string | null>(null);
  const nodes = useMemo(() => flatten(root), [root]);
  const total = useMemo(() => summarize(root), [root]);
  const active = nodes.find((a) => a.id === activeId);
  const canvas = useRef<HTMLDivElement>(null);
  const svg = useRef<SVGSVGElement>(null);
  const cards = useRef(new Map<string, HTMLDivElement>());
  const reduced = useReducedMotion();
  const visible = useMemo(() => {
    const result: { agent: TreeAgent; parent?: string; depth: number }[] = [];
    const walk = (agent: TreeAgent, depth: number, parent?: string) => {
      result.push({ agent, parent, depth });
      if (!folded.includes(agent.id))
        agent.children?.forEach((a) => walk(a, depth + 1, agent.id));
    };
    walk(root, 0);
    return result;
  }, [root, folded]);
  const signature = visible.map(({ agent }) => agent.id).join("\0");
  const [entrances, setEntrances] = useState<{
    signature: string;
    delays: Record<string, number>;
  }>({ signature: "", delays: {} });
  if (entrances.signature !== signature) {
    const delays: Record<string, number> = {};
    let added = 0;
    for (const { agent, parent } of visible) {
      if (agent.id in entrances.delays)
        delays[agent.id] = entrances.delays[agent.id];
      else {
        const newParent = parent && !(parent in entrances.delays);
        delays[agent.id] = !parent
          ? 0
          : newParent
            ? (delays[parent] ?? 0) + 0.2
            : 0.16 + added++ * 0.06;
      }
    }
    setEntrances({ signature, delays });
  }
  useEffect(() => {
    if (now !== undefined || !total.running) return;
    setClock(Date.now());
    const timer = setInterval(() => setClock(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [now, total.running]);
  // Measure animated DOM positions each frame, so SVG edges follow layout transforms.
  useLayoutEffect(() => {
    let frame = 0;
    let until = performance.now() + 1800;
    const draw = () => {
      const host = canvas.current;
      if (!host || !svg.current) return;
      const bounds = host.getBoundingClientRect();
      svg.current
        .querySelectorAll<SVGPathElement>("path[data-child]")
        .forEach((path) => {
          const from = cards.current.get(path.dataset.parent!);
          const to = cards.current.get(path.dataset.child!);
          if (!from || !to) return;
          const a = from.getBoundingClientRect(),
            b = to.getBoundingClientRect();
          const wide =
            host.clientWidth >= 460 && path.dataset.parent === root.id;
          const x1 = (wide ? a.left + a.width / 2 : a.left + 21) - bounds.left;
          const y1 = a.bottom - bounds.top;
          const x2 = (wide ? b.left + b.width / 2 : b.left) - bounds.left;
          const y2 = (wide ? b.top : b.top + 20) - bounds.top;
          const mid = y1 + (y2 - y1) / 2;
          const radius = Math.min(
            8,
            Math.abs(x2 - x1) / 2,
            Math.abs(y2 - mid) / 2,
          );
          const bend = Math.min(8, Math.max(0, (x2 - x1) / 2));
          path.setAttribute(
            "d",
            wide
              ? `M${x1} ${y1}V${mid}${Math.abs(x2 - x1) < 1 ? `V${y2}` : `H${x2 + (x2 > x1 ? -radius : radius)}Q${x2} ${mid} ${x2} ${mid + radius}V${y2}`}`
              : `M${x1} ${y1}V${y2 - bend}Q${x1} ${y2} ${x1 + bend} ${y2}H${x2}`,
          );
        });
      if (performance.now() < until) frame = requestAnimationFrame(draw);
    };
    const refresh = () => {
      cancelAnimationFrame(frame);
      until = performance.now() + 1800;
      draw();
    };
    const observer = new ResizeObserver(refresh);
    if (canvas.current) observer.observe(canvas.current);
    cards.current.forEach((el) => observer.observe(el));
    refresh();
    window.addEventListener("resize", refresh);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
      window.removeEventListener("resize", refresh);
    };
  }, [visible, root.id]);
  function toggle(id: string) {
    const next = folded.includes(id)
      ? folded.filter((x) => x !== id)
      : [...folded, id];
    if (collapsed === undefined) setLocalCollapsed(next);
    onCollapsedChange?.(next);
  }
  function renderNode(agent: TreeAgent, depth = 0): React.ReactNode {
    const branch = summarize(agent),
      hasChildren = !!agent.children?.length,
      isFolded = folded.includes(agent.id);
    return (
      <motion.div
        key={agent.id}
        layout="position"
        role="treeitem"
        aria-label={t(`${agent.name}: ${labels[agent.status]}`)}
        aria-expanded={hasChildren ? !isFolded : undefined}
        data-agent-id={agent.id}
        className={`agt-node agt-depth-${depth === 0 ? "root" : depth === 1 ? "first" : "deep"}`}
        transition={{
          layout: { duration: reduced ? 0 : 0.48, ease: [0.32, 0.72, 0.24, 1] },
        }}
      >
        <GrowingCard
          delay={entrances.delays[agent.id] ?? 0}
          exitDelay={(branch.count - 1) * 0.06}
          cardRef={(el) => {
            if (el) cards.current.set(agent.id, el);
            else cards.current.delete(agent.id);
          }}
          className={`agt-card ${onSelect ? "agt-selectable" : ""} agt-${agent.status}`}
          tabIndex={onSelect ? 0 : undefined}
          onClick={() => onSelect?.(agent)}
          onKeyDown={(event) => {
            if (event.target === event.currentTarget && event.key === "Enter") {
              event.preventDefault();
              onSelect?.(agent);
            }
          }}
        >
          <div className="agt-card-top">
            <span className="agt-avatar">
              {i18nText(
                typeof agent.avatar === "string" ? (
                  <img src={agent.avatar} alt="" />
                ) : (
                  (agent.avatar ?? <StarIcon />)
                ),
              )}
            </span>
            <div className="agt-identity">
              <strong>{i18nText(agent.name)}</strong>
              {i18nText(agent.model && <small>{i18nText(agent.model)}</small>)}
            </div>
            {i18nText(
              agent.status === "waiting" || agent.status === "failed" ? (
                <button
                  className={`agt-status agt-status-${agent.status}`}
                  aria-haspopup="dialog"
                  aria-expanded={activeId === agent.id}
                  onClick={(e) => {
                    e.stopPropagation();
                    openAgent(agent.id);
                  }}
                >
                  <StatusIcon status={agent.status} />
                  {i18nText(labels[agent.status])}
                </button>
              ) : (
                <span className={`agt-status agt-status-${agent.status}`}>
                  <StatusIcon status={agent.status} />
                  {i18nText(labels[agent.status])}
                </span>
              ),
            )}
          </div>
          <div className="agt-task">
            {i18nText(
              agent.tools?.length ? (
                <span className="agt-tools">
                  {i18nText(
                    agent.tools.map((tool, i) => (
                      <span key={i}>{i18nText(tool)}</span>
                    )),
                  )}
                </span>
              ) : null,
            )}
            <span title={t(agent.task)}>{i18nText(agent.task)}</span>
          </div>
          <div className="agt-card-bottom">
            {i18nText(
              showMetrics && (
                <span
                  title={t(
                    hasChildren
                      ? "This branch, with its sub-agents"
                      : "This agent",
                  )}
                >
                  <span className={branch.running ? "agt-shimmer" : ""}>
                    {i18nText(formatCost(branch.cost))}
                  </span>
                  <span className="agt-time">
                    {i18nText(" ")}· {i18nText(duration(agent, now ?? clock))}
                  </span>
                </span>
              ),
            )}
            {i18nText(
              !showMetrics && showDuration && agent.started !== undefined && (
                <span
                  className="agt-demo-metrics"
                  title={t("演示模拟计数：耗时与 token")}
                >
                  <span className="agt-time">
                    {i18nText(duration(agent, now ?? clock))}
                  </span>
                  {i18nText(
                    agent.simulatedTokens !== undefined && (
                      <span
                        className="agt-tokens"
                        data-tokens={agent.simulatedTokens}
                      >
                        {i18nText(
                          agent.simulatedTokens.toLocaleString("en-US"),
                        )}{" "}
                        tok
                      </span>
                    ),
                  )}
                </span>
              ),
            )}
            {i18nText(
              hasChildren && (
                <button
                  className="agt-fold"
                  aria-expanded={!isFolded}
                  aria-label={t(
                    isFolded
                      ? `Show ${branch.count - 1} sub-agents of ${agent.name}`
                      : `Fold the sub-agents of ${agent.name}`,
                  )}
                  onClick={(e) => {
                    e.stopPropagation();
                    toggle(agent.id);
                  }}
                >
                  {i18nText(
                    isFolded
                      ? `+${agent.children!.length}`
                      : agent.children!.length,
                  )}
                  <ChevronDownIcon
                    style={{
                      transform: isFolded ? "rotate(-90deg)" : undefined,
                    }}
                  />
                </button>
              ),
            )}
          </div>
          {i18nText(
            hasChildren && !isFolded && (
              <span className="agt-port" aria-hidden />
            ),
          )}
        </GrowingCard>
        <AnimatePresence propagate>
          {i18nText(
            hasChildren && !isFolded && (
              <motion.div
                key="children"
                role="group"
                className="agt-children"
                layout="position"
                exit={{
                  opacity: 1,
                  transition: {
                    duration: reduced ? 0 : 0.28 + branch.count * 0.06,
                  },
                }}
                transition={{
                  layout: {
                    duration: reduced ? 0 : 0.48,
                    ease: [0.32, 0.72, 0.24, 1],
                  },
                }}
              >
                <AnimatePresence propagate>
                  {i18nText(
                    agent.children!.map((child) =>
                      renderNode(child, depth + 1),
                    ),
                  )}
                </AnimatePresence>
              </motion.div>
            ),
          )}
        </AnimatePresence>
      </motion.div>
    );
  }
  return (
    <MotionConfig reducedMotion="user">
      <section
        className={`agt agt-${style} ${className}`}
        style={
          {
            "--agt-columns": Math.max(1, root.children?.length ?? 1),
            "--agt-depth": Math.max(...visible.map((n) => n.depth)),
            "--agt-hang-depth": Math.max(0, ...visible.map((n) => n.depth - 1)),
          } as CSSProperties
        }
      >
        {i18nText(
          showSummary && (
            <header
              className="agt-summary"
              aria-live="polite"
              aria-atomic="true"
            >
              <span className="agt-title">
                <img src={sparkUrl} width="16" height="14" alt="" />
                {i18nText(title)}
              </span>
              <span className="agt-totals">
                <span>
                  {i18nText(total.count)}{" "}
                  {i18nText(total.count === 1 ? "agent" : "agents")}
                </span>
                {i18nText(
                  total.running > 0 && (
                    <span className="agt-summary-running">
                      {i18nText(total.running)} running
                    </span>
                  ),
                )}
                {i18nText(
                  total.waiting > 0 && (
                    <button
                      onClick={() =>
                        openAgent(nodes.find((a) => a.status === "waiting")!.id)
                      }
                    >
                      {i18nText(total.waiting)} needs you <ChevronDownIcon />
                    </button>
                  ),
                )}
                {i18nText(
                  total.failed > 0 && (
                    <button
                      className="agt-summary-failed"
                      onClick={() =>
                        openAgent(nodes.find((a) => a.status === "failed")!.id)
                      }
                    >
                      {i18nText(total.failed)} failed <ChevronDownIcon />
                    </button>
                  ),
                )}
                {i18nText(
                  showMetrics && <b>{i18nText(formatCost(total.cost))}</b>,
                )}
              </span>
            </header>
          ),
        )}
        <div className="agt-canvas" ref={canvas}>
          <svg className="agt-links" ref={svg} aria-hidden>
            <AnimatePresence>
              {i18nText(
                visible
                  .filter((n) => n.parent)
                  .map(({ agent, parent }) => (
                    <motion.path
                      key={agent.id}
                      data-child={agent.id}
                      data-parent={parent}
                      className={
                        agent.status === "queued" || agent.status === "stopped"
                          ? "agt-link-muted"
                          : ""
                      }
                      initial={{ pathLength: reduced ? 1 : 0, opacity: 0 }}
                      animate={{ pathLength: 1, opacity: 1 }}
                      exit={{
                        pathLength: 0,
                        opacity: 0,
                        transition: {
                          duration: reduced ? 0 : 0.28,
                          delay: reduced ? 0 : 0.14,
                        },
                      }}
                      transition={{
                        duration: reduced ? 0 : 0.38,
                        delay: reduced
                          ? 0
                          : Math.max(
                              0,
                              (entrances.delays[agent.id] ?? 0.16) - 0.16,
                            ),
                        ease: [0.32, 0.72, 0.24, 1],
                      }}
                    />
                  )),
              )}
            </AnimatePresence>
          </svg>
          <div role="tree" aria-label={t(title)}>
            {i18nText(renderNode(root))}
          </div>
        </div>
        <Popover.Root
          open={
            !!active &&
            (active.status === "waiting" || active.status === "failed")
          }
          onOpenChange={(open) => {
            if (!open) setActiveId(null);
          }}
        >
          <Popover.Anchor virtualRef={anchor} />
          <Popover.Portal>
            <Popover.Content
              side="bottom"
              align="end"
              sideOffset={8}
              collisionPadding={12}
              onOpenAutoFocus={(e) => {
                e.preventDefault();
                requestAnimationFrame(() =>
                  document.getElementById(descriptionId + "-primary")?.focus(),
                );
              }}
              aria-label={t(
                active?.status === "failed"
                  ? "Agents that failed"
                  : "Agents that need you",
              )}
              className="agt-dialog"
              aria-describedby={descriptionId}
              onCloseAutoFocus={(event) => {
                event.preventDefault();
                returnFocus.current?.focus();
              }}
            >
              <div className="agt-dialog-heading">
                <span className={`agt-status agt-status-${active?.status}`}>
                  <StatusIcon status={active?.status ?? "waiting"} />
                </span>
                <strong>{i18nText(active?.name)}</strong>
                <span>{i18nText(active?.task)}</span>
              </div>
              <p id={descriptionId}>
                {i18nText(
                  active?.status === "failed"
                    ? (active.error ??
                        "This agent could not complete its task.")
                    : (active?.ask ??
                        "This agent needs your approval to continue."),
                )}
              </p>
              <div className="agt-dialog-actions">
                {i18nText(
                  (active?.status === "failed"
                    ? (["dismiss", "retry"] as const)
                    : (["reject", "approve"] as const)
                  ).map((action) => (
                    <button
                      key={action}
                      id={
                        action === "retry" || action === "approve"
                          ? descriptionId + "-primary"
                          : undefined
                      }
                      disabled={!onResolve}
                      onClick={() => {
                        if (active) onResolve?.(active, action);
                        setActiveId(null);
                      }}
                    >
                      {i18nText(action)}
                    </button>
                  )),
                )}
              </div>
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
      </section>
    </MotionConfig>
  );
}
