import React, { useEffect, useState, useRef } from "react";
import { createRoot } from "react-dom/client";
import {
  MoonIcon,
  SunIcon,
  ReloadIcon,
  CodeIcon,
  EyeOpenIcon,
  PlayIcon,
  PauseIcon,
  ChevronRightIcon,
} from "@radix-ui/react-icons";
import {
  AgentTree,
  type TreeAgent,
  type ResolveAction,
} from "./components/agent-tree";
import { makeTree, mapTree, runAt } from "./demo-data";
import "./style.css";
import "@fontsource-variable/inter";
const DEMO_SPEED = 4;

function App() {
  const epoch = useRef(Date.now());
  const elapsed = useRef(0);
  const [generation, setGeneration] = useState(0);
  const [root, setRoot] = useState(() => runAt(0, epoch.current, DEMO_SPEED));
  const [dark, setDark] = useState(false);
  const [collapsed, setCollapsed] = useState<string[]>([]);
  const [tab, setTab] = useState("preview");
  const [playing, setPlaying] = useState(true);
  const [selected, setSelected] = useState<TreeAgent | null>(null);
  const [variant, setVariant] = useState("clean");
  useEffect(() => {
    document.documentElement.dataset.theme = dark ? "dark" : "light";
  }, [dark]);
  useEffect(() => {
    if (!playing) return;
    const timer = setInterval(() => {
      elapsed.current += 0.4;
      setRoot(runAt(elapsed.current, epoch.current, DEMO_SPEED));
      if (elapsed.current >= 101) setPlaying(false);
    }, 100);
    return () => clearInterval(timer);
  }, [playing, generation]);
  function reset() {
    epoch.current = Date.now();
    elapsed.current = 0;
    setGeneration((g) => g + 1);
    setPlaying(true);
    setRoot(runAt(0, epoch.current, DEMO_SPEED));
    setCollapsed([]);
    setSelected(null);
  }
  function scenario(value: string) {
    setPlaying(false);
    setCollapsed([]);
    setSelected(null);
    setRoot(
      mapTree(makeTree(), (a) =>
        value === "approval" && a.id === "writer"
          ? {
              ...a,
              status: "waiting",
              ask: "Approve a 20% discount on annual plans before publishing.",
            }
          : value === "failure" && a.id === "tester"
            ? {
                ...a,
                status: "failed",
                ended: Date.now(),
                error:
                  "Coupon test failed. Expected $80.00 but checkout returned $100.00.",
              }
            : value === "done"
              ? { ...a, status: "done", ended: Date.now() }
              : value === "queued" && a.id !== "orchestrator"
                ? { ...a, status: "queued", started: undefined, cost: 0 }
                : a,
      ),
    );
  }
  function resolve(agent: TreeAgent, action: ResolveAction) {
    setPlaying(false);
    setRoot((current) =>
      mapTree(current, (a) => {
        if (
          action === "retry" &&
          a.children?.some((child) => child.id === agent.id)
        )
          return {
            ...a,
            children: [
              ...a.children,
              {
                ...agent,
                id: `${agent.id}-retry-${Date.now()}`,
                task: "Fix the coupon test and run all again",
                status: "running",
                cost: 0,
                started: Date.now(),
                ended: undefined,
                error: undefined,
              },
            ],
          };
        if (a.id !== agent.id || action === "retry") return a;
        return {
          ...a,
          status: action === "approve" ? "running" : "stopped",
          ended: action === "approve" ? undefined : Date.now(),
        };
      }),
    );
  }
  const snippet = `import { AgentTree, type TreeAgent } from './components/agent-tree';\n\nconst root: TreeAgent = {\n  id: 'orchestrator',\n  name: 'Orchestrator',\n  model: 'Opus 5.5',\n  task: 'Launch the new pricing page by Friday',\n  status: 'running',\n  cost: 0.49, // own cost, not the branch total\n  started: Date.now(),\n  children: [/* other TreeAgent objects */],\n};\n\n<AgentTree\n  root={root}\n  collapsed={collapsed}\n  onCollapsedChange={setCollapsed}\n  onSelect={(agent) => openDetails(agent)}\n  onResolve={(agent, action) => updateAgent(agent, action)}\n  formatCost={(amount) => '$' + amount.toFixed(2)}\n/>`;
  return (
    <main>
      <nav>
        <span className="brand">
          <CodeIcon /> components
        </span>
        <button
          className="icon-button"
          onClick={() => setDark(!dark)}
          aria-label={dark ? "Use light theme" : "Use dark theme"}
        >
          {dark ? <SunIcon /> : <MoonIcon />}
        </button>
      </nav>
      <div className="page">
        <div className="breadcrumb">
          Components <ChevronRightIcon /> <span>Agent Tree</span>
        </div>
        <h1>Agent Tree</h1>
        <p className="intro">
          Who started whom — an orchestrator and its sub-agents as a live tree,
          with status, cost and time on every card.
        </p>
        <div className="toolbar">
          <div className="tabs">
            <button
              className={tab === "preview" ? "active" : ""}
              onClick={() => setTab("preview")}
            >
              <EyeOpenIcon />
              Preview
            </button>
            <button
              className={tab === "code" ? "active" : ""}
              onClick={() => setTab("code")}
            >
              <CodeIcon />
              Usage
            </button>
          </div>
          <span className="implementation">React · TypeScript</span>
        </div>
        <section
          className={`preview ${variant === "classic" ? "classic" : ""}`}
        >
          <div className="preview-controls">
            <div
              className="theme-toggle"
              role="group"
              aria-label="Preview theme"
            >
              <button
                aria-pressed={!dark}
                onClick={() => setDark(false)}
                aria-label="Light preview"
              >
                <SunIcon />
              </button>
              <button
                aria-pressed={dark}
                onClick={() => setDark(true)}
                aria-label="Dark preview"
              >
                <MoonIcon />
              </button>
            </div>
            <div
              className="style-toggle"
              role="group"
              aria-label="Component style"
            >
              <button
                aria-pressed={variant === "clean"}
                onClick={() => setVariant("clean")}
              >
                Clean
              </button>
              <button
                aria-pressed={variant === "classic"}
                onClick={() => setVariant("classic")}
              >
                Classic
              </button>
            </div>
            <button
              className="icon-button"
              onClick={() => setPlaying(!playing)}
              aria-label={playing ? "Pause simulation" : "Start simulation"}
            >
              {playing ? <PauseIcon /> : <PlayIcon />}
            </button>
            <button
              className="icon-button"
              onClick={reset}
              aria-label="Reset preview"
            >
              <ReloadIcon />
            </button>
          </div>
          {tab === "preview" ? (
            <div className="tree-wrap">
              <AgentTree
                key={generation}
                root={root}
                collapsed={collapsed}
                onCollapsedChange={setCollapsed}
                onResolve={resolve}
                onSelect={setSelected}
                style={variant as "clean" | "classic"}
              />
            </div>
          ) : (
            <pre>{snippet}</pre>
          )}
        </section>
        <div className="scenario-bar">
          <span>Try a state</span>
          {[
            ["running", "Running"],
            ["approval", "Needs you"],
            ["failure", "Failed"],
            ["done", "Completed"],
            ["queued", "Queued"],
          ].map(([id, label]) => (
            <button key={id} onClick={() => scenario(id)}>
              {label}
            </button>
          ))}
        </div>
        {selected && (
          <aside className="details">
            <div>
              <strong>{selected.name}</strong>
              <p>{selected.task}</p>
            </div>
            <button onClick={() => setSelected(null)}>Close</button>
          </aside>
        )}
        <section className="documentation">
          <h2>A tree that follows the work.</h2>
          <p>
            Expand a branch to see its agents. Select a card for details, or use
            a status badge to approve a decision or retry a failed task.
          </p>
          <div className="doc-grid">
            <div>
              <h3>Branch costs</h3>
              <p>
                Each agent supplies its own spend. Parent cards automatically
                include all descendants, even when folded.
              </p>
            </div>
            <div>
              <h3>Your data, your actions</h3>
              <p>
                Update the root as your run changes. Stable IDs preserve the
                cards; callbacks keep decisions in your application.
              </p>
            </div>
          </div>
        </section>
        <footer>
          Independent implementation based on the public affectUI Agent Tree
          preview and API.
        </footer>
      </div>
    </main>
  );
}
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
