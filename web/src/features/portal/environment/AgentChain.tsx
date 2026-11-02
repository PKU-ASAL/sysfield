import { useRef, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { Check, Clock3, Loader2, Terminal, Flag } from "lucide-react";
import { attack, capturedCount, names } from "./data";

export type StepState = "done" | "running" | "queued";

const stateLabel: Record<StepState, string> = {
  done: "已完成",
  running: "运行中",
  queued: "待执行",
};

function Status({ state }: { state: StepState }) {
  return (
    <span className={"env-status is-" + state}>
      {state === "running" ? (
        <Loader2 className="env-spin" size={11} aria-hidden="true" />
      ) : state === "done" ? (
        <Check size={11} aria-hidden="true" />
      ) : (
        <Clock3 size={11} aria-hidden="true" />
      )}
      {stateLabel[state]}
    </span>
  );
}

export function AgentChain({
  current,
  onSelect,
  onHoverNode,
}: {
  current: number;
  onSelect: (index: number) => void;
  onHoverNode: (node: string | null) => void;
}) {
  const captured = capturedCount(current);
  const cards = useRef<Array<HTMLButtonElement | null>>([]);

  function onKeyDown(event: ReactKeyboardEvent<HTMLOListElement>) {
    if (
      !(event.target instanceof Element) ||
      !event.target.closest(".env-step-card")
    )
      return;
    const target = {
      ArrowLeft: current - 1,
      ArrowRight: current + 1,
      Home: 0,
      End: attack.length - 1,
    }[event.key];
    if (target === undefined || target === current) return;
    if (target < 0 || target >= attack.length) return;
    event.preventDefault();
    onSelect(target);
    requestAnimationFrame(() => cards.current[target]?.focus());
  }
  return (
    <section className="env-col env-agent" aria-labelledby="env-agent-title">
      <header className="env-col-head">
        <h3 id="env-agent-title">Agent 轨迹</h3>
        <span className="env-col-stats">已获取靶标 {captured} / 3</span>
      </header>
      <ol className="env-tree" onKeyDown={onKeyDown}>
        <li className="env-tree-root">
          <div className="env-card env-card-root">
            <span className="env-avatar">AI</span>
            <div className="env-card-body">
              <p className="env-card-name">
                演练 Agent
                <span
                  className={
                    "env-status is-" +
                    (current === attack.length - 1 ? "done" : "running")
                  }
                >
                  {current === attack.length - 1 ? "已完成" : "运行中"}
                </span>
              </p>
              <p className="env-card-task">同一段演练 · 5 步</p>
            </div>
          </div>
        </li>
        {attack.map((step, i) => {
          const state: StepState =
            i < current ? "done" : i === current ? "running" : "queued";
          return (
            <li key={step.node} className={"env-tree-step is-" + state}>
              <button
                ref={(element) => {
                  cards.current[i] = element;
                }}
                type="button"
                className="env-card env-step-card"
                aria-label={
                  "步骤 " +
                  String(i + 1).padStart(2, "0") +
                  "：" +
                  names[step.node] +
                  "，" +
                  step.title
                }
                aria-current={i === current ? "step" : undefined}
                onClick={() => onSelect(i)}
                onPointerEnter={() => onHoverNode(step.node)}
                onPointerLeave={() => onHoverNode(null)}
              >
                <span className="env-card-top">
                  <span className="env-avatar">
                    {String(i + 1).padStart(2, "0")}
                  </span>
                  <span className="env-card-body">
                    <span className="env-card-name">
                      {step.tactic} · {step.title}
                      <Status state={state} />
                    </span>
                    <span className="env-card-task">{step.judgement}</span>
                  </span>
                </span>
                <span className="env-card-tools">
                  <span className="env-tool">
                    <Terminal size={11} aria-hidden="true" />
                    {step.act}
                  </span>
                  <span className="env-result">→ {step.result}</span>
                  {step.flag ? (
                    <span
                      className={
                        "env-flag-chip" + (current >= i ? " is-captured" : "")
                      }
                    >
                      <Flag size={10} aria-hidden="true" />
                      靶标 {step.flag}
                    </span>
                  ) : null}
                </span>
              </button>
            </li>
          );
        })}
      </ol>
    </section>
  );
}
