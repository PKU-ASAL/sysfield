import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { Check, ChevronDown, Copy, TriangleAlert } from "lucide-react";
import { useCampaign } from "../campaigns/context";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { ResourceState } from "../../components/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@/components/ui/table";

type Goal = {
  number: number;
  key: string;
  points: number;
  solved: boolean;
  solved_at?: string;
  award_generation?: number;
};
type Lane = {
  assignment_id: string;
  revision_id: string;
  name: string;
  generation: number;
  state: string;
  release: { available: boolean; reason?: string; closing?: boolean };
  goals: Goal[];
  solved: number;
  total: number;
  foreign_submissions: number;
};
type Match = {
  id: string;
  role: string;
  red_team_id: string;
  red_name: string;
  blue_name?: string;
  lanes: Lane[];
};
type Team = {
  id: string;
  name: string;
  email?: string;
  activated: boolean;
  matches: Match[];
};
type ProgressPage = { snapshot_at: string; teams: Team[]; next?: string };
type Submission = {
  id: string;
  occurred_at: string;
  assignment_id: string;
  generation?: number;
  result: string;
  score_delta: number;
  foreign_team_id?: string;
};
const states: Record<string, string> = {
  ready: "已就绪",
  inactive: "未激活",
  preparing: "准备中",
  failed: "失败",
  admin_paused: "管理员暂停",
  suspending: "暂停收敛中",
};
const roles: Record<string, string> = {
  red: "红席",
  blue: "蓝席",
  observer: "观察者",
};
const outcomes: Record<string, string> = {
  correct: "正确",
  already_solved: "重复正确",
  incorrect: "错误",
  closed: "比赛关闭",
  locked: "赛题锁定",
  denied: "策略拒绝",
};
function laneState(lane: Lane) {
  return lane.release.closing
    ? "关闭收敛中"
    : !lane.release.available
      ? lane.release.reason === "force_closed"
        ? "统一关闭"
        : "未解锁"
      : (states[lane.state] ?? lane.state);
}
function Audit({ campaignId, teamId }: { campaignId: string; teamId: string }) {
  const [cursors, setCursors] = useState<string[]>([""]);
  const before = cursors[cursors.length - 1] ?? "";
  const resource = useResource(
    `submission-audit:${campaignId}:${teamId}:${before}`,
    () =>
      adminApi.get<{ items: Submission[]; next?: string }>(
        `/v1/campaigns/${encodeURIComponent(campaignId)}/submissions?team_id=${encodeURIComponent(teamId)}&before=${encodeURIComponent(before)}`,
      ),
  );
  return (
    <ResourceState resource={resource}>
      {resource.data && (
        <>
          <p className="text-sm text-muted-foreground">
            仅显示功能上线后已记录的提交。异常是核查线索，不自动扣分。
          </p>
          {resource.data.items.length === 0 ? (
            <p role="status">暂无提交记录</p>
          ) : (
            <div className="max-h-80 overflow-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>环境 / 代次</TableHead>
                    <TableHead>结果</TableHead>
                    <TableHead>得分变化</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {resource.data.items.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell>
                        {new Date(item.occurred_at).toLocaleString()}
                      </TableCell>
                      <TableCell>
                        <span className="font-mono text-xs">
                          {item.assignment_id}
                        </span>{" "}
                        · G{item.generation ?? "?"}
                      </TableCell>
                      <TableCell>
                        {outcomes[item.result] ?? item.result}
                        {item.foreign_team_id && (
                          <span className="ml-2 text-destructive">
                            跨队匹配 · {item.foreign_team_id}
                          </span>
                        )}
                      </TableCell>
                      <TableCell>{item.score_delta}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          <div className="flex gap-2">
            <Button
              variant="outline"
              disabled={cursors.length === 1}
              onClick={() => setCursors((c) => c.slice(0, -1))}
            >
              上一页记录
            </Button>
            <Button
              variant="outline"
              disabled={!resource.data.next}
              onClick={() =>
                setCursors((c) => [...c, resource.data?.next ?? ""])
              }
            >
              下一页记录
            </Button>
          </div>
        </>
      )}
    </ResourceState>
  );
}
export function TeamProgress({ initialTeam = "" }: { initialTeam?: string }) {
  const { campaign } = useCampaign();
  const [input, setInput] = useState(initialTeam);
  const [search, setSearch] = useState(initialTeam);
  const [cursors, setCursors] = useState<string[]>([""]);
  const after = cursors[cursors.length - 1] ?? "";
  const [expanded, setExpanded] = useState<string | undefined>(
    initialTeam || undefined,
  );
  const [auditTeam, setAuditTeam] = useState<Team>();
  const [goalRef, setGoalRef] = useState<{
    team: string;
    assignment: string;
    number: number;
  }>();
  const [visible, setVisible] = useState(
    () => document.visibilityState === "visible",
  );
  useEffect(() => {
    const change = () => setVisible(document.visibilityState === "visible");
    document.addEventListener("visibilitychange", change);
    return () => document.removeEventListener("visibilitychange", change);
  }, []);
  const query = `after=${encodeURIComponent(after)}&search=${encodeURIComponent(search)}&limit=25`;
  const path = `/v1/campaigns/${encodeURIComponent(campaign.id)}/team-progress?${query}`;
  const resource = useResource(
    `team-progress:${campaign.id}:${query}`,
    () => adminApi.get<ProgressPage>(path),
    visible ? 15000 : 0,
  );
  const goalTeam = resource.data?.teams.find((t) => t.id === goalRef?.team);
  const goalLane = goalTeam?.matches
    .flatMap((m) => m.lanes)
    .find((l) => l.assignment_id === goalRef?.assignment);
  const goal = goalLane?.goals.find((g) => g.number === goalRef?.number);
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <form
          className="flex flex-wrap gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            setSearch(input.trim());
            setCursors([""]);
            setExpanded(undefined);
          }}
        >
          <Input
            aria-label="搜索队名或队伍 ID"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder="队名或队伍 ID"
            className="w-64 max-w-full"
          />
          <Button variant="outline" type="submit">
            搜索队伍
          </Button>
        </form>
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" onClick={resource.refresh}>
            刷新进度
          </Button>
          <a
            className="inline-flex items-center rounded-md border px-3 py-2 text-sm"
            href={path + "&format=csv"}
          >
            导出当前页 CSV
          </a>
        </div>
      </div>
      <p className="text-sm text-muted-foreground">
        每 15
        秒刷新；隐藏页面暂停轮询。检查点表示计分目标，环境状态取持久快照，实时资源请进入环境详情。蓝席和观察者展示对应红席进度。
      </p>
      <ResourceState resource={resource}>
        {resource.data && (
          <>
            <p className="text-xs text-muted-foreground">
              快照：{new Date(resource.data.snapshot_at).toLocaleString()}
            </p>
            {resource.data.teams.length === 0 ? (
              <p role="status">暂无符合条件的队伍</p>
            ) : (
              <div className="overflow-x-auto rounded-md border">
                <Table aria-label="队伍赛题进度">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="sticky left-0 z-10 min-w-48 bg-background">
                        队伍
                      </TableHead>
                      {campaign.scenarios.map((sc) => (
                        <TableHead className="min-w-36" key={sc.revision_id}>
                          {sc.display_name || sc.revision_id}
                        </TableHead>
                      ))}
                      <TableHead>记录</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {resource.data.teams.map((team) => (
                      <TableRow key={team.id}>
                        <TableCell className="sticky left-0 bg-background">
                          <Button
                            variant="ghost"
                            onClick={() =>
                              setExpanded(
                                expanded === team.id ? undefined : team.id,
                              )
                            }
                            aria-label={`展开 ${team.name || team.id}`}
                            aria-expanded={expanded === team.id}
                          >
                            <ChevronDown
                              className={
                                expanded === team.id ? "rotate-180" : ""
                              }
                            />
                            {team.name || team.id}
                          </Button>
                          <div className="flex items-center gap-1 text-xs text-muted-foreground">
                            <span className="font-mono">{team.id}</span>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={`复制 ${team.id}`}
                              onClick={() =>
                                void navigator.clipboard.writeText(team.id)
                              }
                            >
                              <Copy />
                            </Button>
                          </div>
                          <span className="text-xs text-muted-foreground">
                            {team.activated ? "已激活" : "待激活"}
                            {team.matches.length === 0
                              ? " · 等待配对/分配"
                              : ""}
                          </span>
                        </TableCell>
                        {campaign.scenarios.map((sc) => {
                          const lanes = team.matches.flatMap((m) =>
                            m.lanes
                              .filter((l) => l.revision_id === sc.revision_id)
                              .map((l) => ({ lane: l, match: m })),
                          );
                          return (
                            <TableCell key={sc.revision_id}>
                              {lanes.length === 0 ? (
                                <span className="text-muted-foreground">
                                  未分配
                                </span>
                              ) : (
                                lanes.map(({ lane, match }) => (
                                  <div
                                    key={match.id}
                                    className="space-y-1 py-1"
                                  >
                                    <span className="font-medium">
                                      {lane.solved}/{lane.total}
                                    </span>
                                    <span className="ml-2 text-xs text-muted-foreground">
                                      {roles[match.role]}
                                    </span>
                                    <p className="text-xs text-muted-foreground">
                                      {laneState(lane)}
                                    </p>
                                    {lane.foreign_submissions > 0 && (
                                      <span className="inline-flex items-center gap-1 text-xs text-destructive">
                                        <TriangleAlert size={12} />
                                        {lane.foreign_submissions} 次异常
                                      </span>
                                    )}
                                  </div>
                                ))
                              )}
                            </TableCell>
                          );
                        })}
                        <TableCell>
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => setAuditTeam(team)}
                          >
                            提交记录
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
            {resource.data.teams
              .filter((t) => t.id === expanded)
              .map((team) => (
                <section
                  key={team.id}
                  aria-label={`${team.name}的赛题泳道`}
                  className="space-y-5 rounded-md border p-4"
                >
                  <h3 className="font-semibold">{team.name} · 赛题进度</h3>
                  {team.matches.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                      尚未分配对局或环境。
                    </p>
                  ) : (
                    team.matches.map((match) => (
                      <div key={match.id} className="space-y-3">
                        <p className="text-sm">
                          {roles[match.role]} · 红席 {match.red_name}
                          {match.blue_name ? ` / 蓝席 ${match.blue_name}` : ""}
                          <span className="ml-2 font-mono text-xs text-muted-foreground">
                            {match.id}
                          </span>
                        </p>
                        {match.lanes.map((lane) => (
                          <div
                            key={lane.assignment_id}
                            className="flex flex-col gap-3 border-t py-3 sm:flex-row"
                          >
                            <div className="w-full shrink-0 sm:w-52">
                              <Link
                                className="font-medium underline-offset-4 hover:underline"
                                to={`/admin/campaigns/${encodeURIComponent(campaign.id)}/environments/${encodeURIComponent(lane.assignment_id)}`}
                              >
                                {lane.name}
                              </Link>
                              <p className="text-xs text-muted-foreground">
                                {lane.solved}/{lane.total} · {laneState(lane)} ·
                                G{lane.generation}
                              </p>
                            </div>
                            <div className="flex min-w-0 flex-1 flex-wrap gap-2">
                              {lane.goals.length === 0 ? (
                                <span className="text-sm text-muted-foreground">
                                  没有计分检查点
                                </span>
                              ) : (
                                lane.goals.map((goal) => (
                                  <button
                                    key={goal.number}
                                    type="button"
                                    aria-label={`检查点 ${goal.number}：${goal.solved ? "已完成" : "未完成"}`}
                                    data-state={
                                      goal.solved ? "solved" : "unsolved"
                                    }
                                    onClick={() =>
                                      setGoalRef({
                                        team: team.id,
                                        assignment: lane.assignment_id,
                                        number: goal.number,
                                      })
                                    }
                                    className={`flex size-8 items-center justify-center rounded-md border text-xs focus-visible:outline-2 focus-visible:outline-ring ${goal.solved ? "border-ok/40 bg-ok/15 text-ok" : "border-border bg-muted text-muted-foreground"}`}
                                    title={`检查点 ${goal.number} · ${goal.points} 分`}
                                  >
                                    {goal.solved ? (
                                      <Check size={16} />
                                    ) : (
                                      goal.number
                                    )}
                                  </button>
                                ))
                              )}
                            </div>
                            {lane.foreign_submissions > 0 && (
                              <Button
                                variant="ghost"
                                size="sm"
                                className="text-destructive"
                                onClick={() =>
                                  setAuditTeam({
                                    ...team,
                                    id: match.red_team_id,
                                    name: match.red_name,
                                  })
                                }
                              >
                                <TriangleAlert />
                                异常提交 {lane.foreign_submissions} 次
                              </Button>
                            )}
                          </div>
                        ))}
                      </div>
                    ))
                  )}
                </section>
              ))}
            <div className="flex gap-2">
              <Button
                variant="outline"
                disabled={cursors.length === 1}
                onClick={() => {
                  setCursors((c) => c.slice(0, -1));
                  setExpanded(undefined);
                }}
              >
                上一页队伍
              </Button>
              <Button
                variant="outline"
                disabled={!resource.data.next}
                onClick={() => {
                  setCursors((c) => [...c, resource.data?.next ?? ""]);
                  setExpanded(undefined);
                }}
              >
                下一页队伍
              </Button>
            </div>
          </>
        )}
      </ResourceState>
      <Dialog
        open={!!goal}
        onOpenChange={(open) => {
          if (!open) setGoalRef(undefined);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>检查点 {goal?.number}</DialogTitle>
            <DialogDescription>
              {goalLane?.name} · {goalTeam?.name}
            </DialogDescription>
          </DialogHeader>
          {goal && goalLane && (
            <>
              <p>
                {goal.solved ? "已完成" : "未完成"} · {goal.points} 分
              </p>
              <p>当前环境 G{goalLane.generation}</p>
              {goal.solved && (
                <p>
                  完成于{" "}
                  {goal.award_generation === undefined
                    ? "历史代次未知"
                    : `G${goal.award_generation}`}{" "}
                  ·{" "}
                  {goal.solved_at
                    ? new Date(goal.solved_at).toLocaleString()
                    : ""}
                </p>
              )}
              <p className="font-mono text-xs text-muted-foreground">
                {goalLane.assignment_id} / {goal.key}
              </p>
            </>
          )}
          <Button variant="outline" onClick={() => setGoalRef(undefined)}>
            关闭
          </Button>
        </DialogContent>
      </Dialog>
      <Dialog
        open={!!auditTeam}
        onOpenChange={(open) => {
          if (!open) setAuditTeam(undefined);
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{auditTeam?.name} · 提交记录</DialogTitle>
            <DialogDescription>只读审计，不包含 flag 内容</DialogDescription>
          </DialogHeader>
          {auditTeam && (
            <Audit
              key={`${campaign.id}:${auditTeam.id}`}
              campaignId={campaign.id}
              teamId={auditTeam.id}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
