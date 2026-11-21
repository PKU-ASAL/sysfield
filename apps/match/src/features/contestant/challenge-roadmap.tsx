import { useId, useMemo, useState, type ReactNode } from "react";
import {
  ArrowRight,
  CheckCircle2,
  GitBranch,
  LayoutGrid,
  LockKeyhole,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Choice, LinkButton } from "../../components/page";
import type {
  AssignmentSummary,
  CampaignDetail,
  ContestantMe,
  FlagProgress,
} from "../../types";
import { PHASE } from "../../lib/format";
import {
  buildRoadmap,
  nodeHeight,
  nodeWidth,
  progressComplete,
  relatedNodes,
  roadmapStatus,
  type RoadmapNode,
} from "./roadmap-model";
import { useRoadmapProgress, type ProgressEntry } from "./use-roadmap-progress";
import { releaseMessage } from "./release-status";
import "./challenge-roadmap.css";

export function ChallengeRoadmap({
  me,
  campaign,
  children,
  hrefFor,
}: {
  me: ContestantMe;
  campaign?: CampaignDetail;
  children: ReactNode;
  hrefFor: (assignment: AssignmentSummary) => string;
}) {
  const [view, setView] = useState("map");
  const assignments = me.assignments.filter(
    (assignment) => !assignment.retired,
  );
  const groups = Array.from(
    new Set(assignments.map((assignment) => assignment.match_id ?? "unknown")),
  );
  const [requestedMatch, setRequestedMatch] = useState<string>();
  const match =
    requestedMatch && groups.includes(requestedMatch)
      ? requestedMatch
      : groups[0];
  const visible = assignments.filter(
    (assignment) => (assignment.match_id ?? "unknown") === match,
  );
  return (
    <section className="flex min-w-0 flex-col gap-3" aria-label="赛题展示">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-4">
          <h2 className="text-base font-semibold">赛题</h2>
          <ToggleGroup
            aria-label="赛题显示方式"
            value={[view]}
            onValueChange={(values) => {
              if (values.length) setView(String(values[0]));
            }}
            variant="outline"
            size="sm"
            spacing={0}
          >
            <ToggleGroupItem value="map" aria-label="路线图">
              <GitBranch />
              路线图
            </ToggleGroupItem>
            <ToggleGroupItem value="cards" aria-label="卡片">
              <LayoutGrid />
              卡片
            </ToggleGroupItem>
          </ToggleGroup>
        </div>
        <span className="text-xs text-muted-foreground">
          {match === "unknown" ? assignments.length : visible.length}{" "}
          个当前对局赛题
          {groups.length > 1
            ? ` · 共 ${groups.length} 场对局`
            : " · 按前置关系排列"}
        </span>
      </div>
      {view === "cards" ? (
        children
      ) : (
        <>
          {groups.length > 1 && (
            <Choice
              label="选择对局"
              value={match}
              onChange={setRequestedMatch}
              options={groups.map((group) => {
                const assignment = assignments.find(
                  (row) => (row.match_id ?? "unknown") === group,
                )!;
                return {
                  value: group,
                  label: `${assignment.red_team_name || assignment.red_team_id || me.name} · ${group === "unknown" ? "对局身份待更新" : group}`,
                };
              })}
            />
          )}
          <Roadmap
            key={`${me.campaign_id}:${me.team_id}:${match}`}
            assignments={visible}
            campaign={campaign}
            identity={`${me.campaign_id}:${me.team_id}:${match}`}
            hrefFor={hrefFor}
          />
        </>
      )}
    </section>
  );
}

function ProgressText({
  assignment,
  entry,
}: {
  assignment: AssignmentSummary;
  entry?: ProgressEntry;
}) {
  if (assignment.seat_role !== "red") return <>蓝队席位 · 只读观测</>;
  if (entry?.error) return <>进度读取失败</>;
  if (!entry?.data) return <>进度读取中</>;
  if (!entry.data.items.length) return <>暂无计分点</>;
  return (
    <>
      计分点 {entry.data.solved} / {entry.data.items.length}
    </>
  );
}

function Status({
  assignment,
  progress,
}: {
  assignment: AssignmentSummary;
  progress?: FlagProgress;
}) {
  const status = roadmapStatus(assignment, progress);
  return (
    <span className={`roadmap-status roadmap-tone-${status.tone}`}>
      {status.tone === "ok" ? (
        <CheckCircle2 />
      ) : status.tone === "muted" ? (
        <LockKeyhole />
      ) : (
        <span className="roadmap-dot" />
      )}
      {status.label}
    </span>
  );
}

function Roadmap({
  assignments,
  campaign,
  identity,
  hrefFor,
}: {
  assignments: AssignmentSummary[];
  campaign?: CampaignDetail;
  identity: string;
  hrefFor: (assignment: AssignmentSummary) => string;
}) {
  const graph = useMemo(
    () => buildRoadmap(assignments, campaign),
    [assignments, campaign],
  );
  const [selectedId, setSelectedId] = useState<string>();
  const [highlight, setHighlight] = useState(false);
  const selected =
    graph.nodes.find((node) => node.assignment.assignment_id === selectedId) ??
    graph.nodes.find((node) => node.assignment.active) ??
    graph.nodes[0];
  const progress = useRoadmapProgress(identity, assignments);
  const markerId = useId().replace(/:/g, "");
  const related = selected
    ? relatedNodes(selected.assignment.assignment_id, graph.edges)
    : new Set<string>();
  const knownProgress = graph.nodes.filter(
    (node) =>
      progress.data?.[node.assignment.assignment_id]?.data?.items.length,
  );
  const completeCount = knownProgress.filter((node) =>
    progressComplete(progress.data?.[node.assignment.assignment_id]?.data),
  ).length;
  function select(node: RoadmapNode) {
    setSelectedId(node.assignment.assignment_id);
    setHighlight(true);
  }
  if (!selected) return null;
  const entry = progress.data?.[selected.assignment.assignment_id];
  const prerequisites = graph.invalid
    ? []
    : graph.nodes.filter((node) =>
        (selected.parents.length
          ? selected.parents
          : selected.serverMissingParents
        ).includes(node.assignment.assignment_id),
      );
  const successors = graph.invalid
    ? []
    : graph.nodes.filter((node) =>
        node.parents.includes(selected.assignment.assignment_id),
      );
  const release = selected.assignment.release;
  const blocked =
    !release?.available ||
    release.closing ||
    selected.assignment.suspend_pending ||
    selected.assignment.admin_paused ||
    selected.assignment.admin_archived;
  const reason = selected.assignment.admin_paused
    ? "管理员已暂停此环境"
    : selected.assignment.admin_archived
      ? "此环境已归档"
      : release?.closing || selected.assignment.suspend_pending
        ? "环境正在关闭，请等待清理完成"
        : releaseMessage(selected.assignment);
  return (
    <>
      {(graph.incomplete || graph.invalid) && (
        <p role="status" className="text-sm text-muted-foreground">
          {graph.invalid
            ? "前置关系无效，暂不展示连线。"
            : "部分前置关系不可用，仅展示当前对局中能够确认的关联。"}
        </p>
      )}
      <div className="roadmap-workspace">
        <div className="roadmap-map" role="region" aria-label="赛题路线图">
          <div className="roadmap-toolbar">
            <span className="flex items-center gap-2">
              <GitBranch className="size-4" />
              {highlight
                ? "高亮选中赛题的前置与后续路径"
                : "按前置关系排列 · 从左向右推进"}
            </span>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setHighlight(false)}
            >
              显示全部关联
            </Button>
          </div>
          <div
            className="roadmap-scroll"
            role="group"
            aria-label="关系图画布"
            tabIndex={0}
          >
            <div
              className="roadmap-canvas"
              style={{
                width: Math.max(320, graph.width),
                height: Math.max(420, graph.height),
              }}
              onKeyDown={(event) => {
                const target = graph.nodes
                  .filter((node) => {
                    if (event.key === "ArrowLeft")
                      return node.left < selected.left;
                    if (event.key === "ArrowRight")
                      return node.left > selected.left;
                    if (event.key === "ArrowUp") return node.top < selected.top;
                    if (event.key === "ArrowDown")
                      return node.top > selected.top;
                    return false;
                  })
                  .sort(
                    (left, right) =>
                      Math.hypot(
                        left.left - selected.left,
                        left.top - selected.top,
                      ) -
                      Math.hypot(
                        right.left - selected.left,
                        right.top - selected.top,
                      ),
                  )[0];
                const next =
                  event.key === "Home"
                    ? graph.nodes[0]
                    : event.key === "End"
                      ? graph.nodes[graph.nodes.length - 1]
                      : target;
                if (next) {
                  event.preventDefault();
                  select(next);
                  document
                    .getElementById(`roadmap-${next.assignment.assignment_id}`)
                    ?.focus();
                }
              }}
            >
              <svg
                className="roadmap-connections"
                width={Math.max(320, graph.width)}
                height={Math.max(420, graph.height)}
                role="img"
                aria-label="赛题前置关系图，箭头由前置赛题指向后续赛题"
              >
                <defs>
                  <marker
                    id={markerId}
                    viewBox="0 0 10 10"
                    refX="9"
                    refY="5"
                    markerWidth="5"
                    markerHeight="5"
                    orient="auto-start-reverse"
                  >
                    <path
                      d="M1 1 L9 5 L1 9"
                      fill="none"
                      stroke="context-stroke"
                      strokeWidth="1.5"
                    />
                  </marker>
                </defs>
                {graph.edges.map((edge) => {
                  const finished = progressComplete(
                    progress.data?.[edge.source]?.data,
                  );
                  const focused =
                    highlight &&
                    related.has(edge.source) &&
                    related.has(edge.target);
                  return (
                    <path
                      key={`${edge.source}:${edge.target}`}
                      data-edge={`${edge.source}:${edge.target}`}
                      className={`roadmap-edge ${finished ? "finished" : "pending"} ${focused ? "highlight" : highlight ? "faded" : ""}`}
                      d={edge.path}
                      markerEnd={`url(#${markerId})`}
                    >
                      <title>
                        {
                          graph.nodes.find(
                            (node) =>
                              node.assignment.assignment_id === edge.source,
                          )?.name
                        }{" "}
                        前置于{" "}
                        {
                          graph.nodes.find(
                            (node) =>
                              node.assignment.assignment_id === edge.target,
                          )?.name
                        }
                      </title>
                    </path>
                  );
                })}
              </svg>
              {graph.nodes.map((node, index) => {
                const id = node.assignment.assignment_id;
                const nodeProgress = progress.data?.[id];
                return (
                  <button
                    key={id}
                    type="button"
                    className={`roadmap-node ${selected.assignment.assignment_id === id ? "selected" : ""} ${highlight && !related.has(id) ? "dim" : ""}`}
                    id={`roadmap-${id}`}
                    data-task={id}
                    style={{
                      left: node.left,
                      top: node.top,
                      width: nodeWidth,
                      height: nodeHeight,
                    }}
                    aria-label={node.name}
                    aria-describedby={`roadmap-status-${id}`}
                    aria-pressed={selected.assignment.assignment_id === id}
                    tabIndex={selected.assignment.assignment_id === id ? 0 : -1}
                    onFocus={() => select(node)}
                    onClick={() => select(node)}
                  >
                    <span className="roadmap-node-top">
                      <span className="font-mono text-[10px] text-muted-foreground">
                        {String(index + 1).padStart(2, "0")}
                      </span>
                      <span id={`roadmap-status-${id}`}>
                        <Status
                          assignment={node.assignment}
                          progress={nodeProgress?.data}
                        />
                      </span>
                    </span>
                    <strong
                      className="line-clamp-2 break-words text-sm font-medium"
                      title={node.name}
                    >
                      {node.name}
                    </strong>
                    <span className="roadmap-node-bottom">
                      <ProgressText
                        assignment={node.assignment}
                        entry={nodeProgress}
                      />
                      <span>
                        {PHASE[node.assignment.phase]?.label ??
                          node.assignment.phase}
                      </span>
                    </span>
                    {nodeProgress?.data &&
                      nodeProgress.data.items.length > 0 && (
                        <span className="roadmap-progress" aria-hidden="true">
                          <span
                            style={{
                              width: `${(100 * nodeProgress.data.solved) / nodeProgress.data.items.length}%`,
                            }}
                          />
                        </span>
                      )}
                  </button>
                );
              })}
            </div>
          </div>
          <div className="roadmap-legend">
            <span>
              <i className="complete" />
              前置已完成
            </span>
            <span>
              <i />
              前置未完成或未知
            </span>
            <span className="ml-auto">
              {completeCount} 题已确认完成 · 点击赛题查看关系
            </span>
          </div>
        </div>
        <aside
          className="roadmap-detail"
          role="complementary"
          aria-label="赛题详情"
        >
          <div>
            <div className="roadmap-detail-kicker">
              <span>赛题详情</span>
              <Status assignment={selected.assignment} progress={entry?.data} />
            </div>
            <h3 className="mt-2 break-words text-lg font-semibold">
              {selected.name}
            </h3>
            <p className="mt-2 text-xs text-muted-foreground">
              {selected.assignment.seat_role === "blue"
                ? "蓝队席位 · 只读观测"
                : selected.assignment.active
                  ? "红队席位 · 当前活跃赛题"
                  : "红队席位"}
            </p>
          </div>
          <div className="roadmap-detail-facts">
            <div>
              <span>完成进度</span>
              <p>
                <ProgressText assignment={selected.assignment} entry={entry} />
              </p>
            </div>
            {entry?.data && (
              <div>
                <span>已获积分</span>
                <p>{entry.data.score} 分</p>
              </div>
            )}
          </div>
          {entry?.error && (
            <Button
              size="sm"
              variant="outline"
              onClick={progress.refresh}
              disabled={progress.refreshing}
            >
              重试进度
            </Button>
          )}
          <div>
            <h4>
              前置赛题{" "}
              <span>
                {selected.assignment.match_id &&
                selected.ruleKnown &&
                !graph.invalid
                  ? selected.parents.length || selected.unavailableParents
                    ? "需要全部完成"
                    : "无前置要求"
                  : "关系待确认"}
              </span>
            </h4>
            <div className="roadmap-relations">
              {prerequisites.map((node) => (
                <Button
                  key={node.assignment.assignment_id}
                  variant="outline"
                  onClick={() => select(node)}
                >
                  <span className="min-w-0 flex-1 break-words">
                    {node.name}
                  </span>
                  {progressComplete(
                    progress.data?.[node.assignment.assignment_id]?.data,
                  ) ? (
                    <CheckCircle2 className="text-ok" aria-label="已完成" />
                  ) : (
                    <ArrowRight />
                  )}
                </Button>
              ))}
            </div>
            {selected.unavailableParents > 0 && (
              <p className="mt-2 text-xs text-muted-foreground">
                {selected.unavailableParents} 项前置关系无法在当前对局中确认。
              </p>
            )}
          </div>
          <p className="roadmap-notice">
            {blocked
              ? reason
              : release?.mode === "force_open"
                ? "管理员统一开放，当前不受前置条件限制。"
                : "本题已开放。完成状态与开放状态分别展示，切换环境需在详情页操作。"}
            {release?.reason === "prerequisites_unsolved" &&
              " 需要完成全部前置赛题的所有计分点。"}
          </p>
          <div>
            <h4>
              后续赛题{" "}
              <span>
                {successors.length
                  ? "完成本题后推进"
                  : graph.incomplete || graph.invalid
                    ? "关系待确认"
                    : "无后续赛题"}
              </span>
            </h4>
            <div className="roadmap-relations">
              {successors.map((node) => (
                <Button
                  key={node.assignment.assignment_id}
                  variant="outline"
                  onClick={() => select(node)}
                >
                  <span className="min-w-0 flex-1 break-words">
                    {node.name}
                  </span>
                  <ArrowRight />
                </Button>
              ))}
            </div>
          </div>
          <div className="roadmap-detail-action">
            {!release?.available ? (
              <Button disabled>
                <LockKeyhole />
                {release?.reason === "prerequisites_unsolved"
                  ? "完成前置后解锁"
                  : "当前不可访问"}
              </Button>
            ) : (
              <LinkButton to={hrefFor(selected.assignment)}>
                {selected.assignment.seat_role === "blue"
                  ? "查看观测"
                  : "查看赛题"}
                <ArrowRight />
              </LinkButton>
            )}
            <p>查看关系不会启动或切换环境</p>
          </div>
        </aside>
      </div>
      <p className="text-xs text-muted-foreground">
        箭头指向后续赛题；全部前置完成后由服务端判定解锁。环境就绪不代表赛题已完成。
      </p>
    </>
  );
}
