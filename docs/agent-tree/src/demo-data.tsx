import {
  CodeIcon,
  GlobeIcon,
  GitHubLogoIcon,
  FileTextIcon,
  StarIcon,
} from "@radix-ui/react-icons";
import type { TreeAgent } from "./components/agent-tree";
const markUrls = import.meta.glob("./assets/reference-marks/*.svg", {
  eager: true,
  query: "?url",
  import: "default",
}) as Record<string, string>;
function mark(name: string) {
  return markUrls[`./assets/reference-marks/${name}.svg`];
}
function toolMarks(name: string) {
  return Object.keys(markUrls)
    .filter((key) => key.includes(`/${name}-tool-`))
    .sort()
    .map((key) => <img src={markUrls[key]} alt="" />);
}

function rawTree(now = Date.now()): TreeAgent {
  return {
    id: "orchestrator",
    name: "Orchestrator",
    model: "Opus 5.5",
    status: "running",
    task: "Launch the new pricing page by Friday",
    cost: 0.49,
    started: now - 44000,
    avatar: <StarIcon />,
    tools: [<GlobeIcon />, <FileTextIcon />, <GitHubLogoIcon />],
    children: [
      {
        id: "researcher",
        name: "Researcher",
        model: "Sonnet 5.5",
        status: "running",
        task: "Compare the pricing of five competitors",
        cost: 0.15,
        started: now - 38000,
        tools: [<GlobeIcon />, <FileTextIcon />],
        children: [
          {
            id: "scraper",
            name: "Scraper",
            model: "Gemini 3.8 Flash",
            status: "done",
            task: "Read the pricing pages of Linear, Notion and three more",
            cost: 0.03,
            started: now - 35000,
            ended: now - 13000,
            tools: [<GlobeIcon />],
          },
          {
            id: "analyst",
            name: "Analyst",
            model: "Sonnet 5.5",
            status: "running",
            task: "Summarize 120 G2 reviews that mention price",
            cost: 0.07,
            started: now - 23000,
            tools: [<FileTextIcon />],
          },
        ],
      },
      {
        id: "writer",
        name: "Writer",
        model: "Sonnet 5.5",
        status: "running",
        task: "Write the copy for the three plans",
        cost: 0.11,
        started: now - 33000,
        tools: [<FileTextIcon />],
      },
      {
        id: "coder",
        name: "Coder",
        model: "GPT-6 Sol",
        status: "running",
        task: "Build the page and wire up checkout",
        cost: 0.17,
        started: now - 28000,
        avatar: <CodeIcon />,
        tools: [<CodeIcon />, <GitHubLogoIcon />],
        children: [
          {
            id: "tester",
            name: "Tester",
            model: "GPT-6 Mini",
            status: "running",
            task: "Write and run the checkout tests",
            cost: 0.02,
            started: now - 15000,
            avatar: <CodeIcon />,
            tools: [<CodeIcon />],
          },
        ],
      },
    ],
  };
}
export function mapTree(
  root: TreeAgent,
  fn: (a: TreeAgent) => TreeAgent,
): TreeAgent {
  return fn({
    ...root,
    children: root.children?.map((child) => mapTree(child, fn)),
  });
}

// Births are data events, not an animation that reveals an already complete tree.
export const births: Record<string, number> = {
  orchestrator: 0,
  researcher: 6,
  writer: 11,
  scraper: 14,
  coder: 16,
  analyst: 21,
  tester: 29,
};
export function runAt(
  seconds: number,
  epoch: number,
  timeScale = 1,
): TreeAgent {
  const base = makeTree(epoch);
  const build = (a: TreeAgent): TreeAgent => {
    const born = births[a.id] ?? 0;
    const end: Record<string, number> = {
      scraper: 36,
      analyst: 48,
      researcher: 51,
      writer: 80,
      coder: 96,
      orchestrator: 101,
      tester: 56,
    };
    const finished = seconds >= end[a.id];
    const elapsed = Math.max(0, Math.min(seconds, end[a.id]) - born);
    return {
      ...a,
      started: epoch + (born * 1000) / timeScale,
      ended: finished ? epoch + (end[a.id] * 1000) / timeScale : undefined,
      status: finished
        ? a.id === "tester"
          ? "failed"
          : "done"
        : a.id === "writer" && seconds >= 48 && seconds < 62
          ? "waiting"
          : "running",
      ask: "Approve the annual plan discount of 20% before I publish the pricing copy.",
      error:
        "The checkout coupon test failed: expected $80.00, received $100.00.",
      cost:
        Math.round(
          elapsed *
            ({
              orchestrator: 0.011,
              researcher: 0.004,
              writer: 0.00275,
              coder: 0.006,
              scraper: 0.0014,
              analyst: 0.003,
              tester: 0.0015,
            }[a.id] ?? 0.002) *
            100,
        ) / 100,
      children: a.children
        ?.filter((child) => seconds >= (births[child.id] ?? 0))
        .map(build),
    };
  };
  const result = build(base);
  if (seconds >= 61) {
    const coder = result.children?.find((a) => a.id === "coder");
    const tester = coder?.children?.[0];
    if (coder && tester)
      coder.children!.push({
        ...tester,
        id: "tester-retry",
        task: "Fix the coupon test and run all again",
        started: epoch + 61000 / timeScale,
        ended: seconds >= 87 ? epoch + 87000 / timeScale : undefined,
        status: seconds >= 87 ? "done" : "running",
        cost: Math.round(Math.min(seconds - 61, 26) * 0.0016 * 100) / 100,
        error: undefined,
      });
  }
  return result;
}

export function makeTree(now = Date.now()): TreeAgent {
  return mapTree(rawTree(now), (a) => ({
    ...a,
    avatar: mark(a.name.toLowerCase()) ?? a.avatar,
    tools: toolMarks(a.name.toLowerCase()),
  }));
}
