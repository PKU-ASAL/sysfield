import { errorMessage } from "../../lib/errors";
import { ResetRequests } from "./reset-requests";
import EnvironmentResources from "./resources";
import EnvironmentInventory from "./inventory";
import EnvironmentRuntime from "./runtime";
import { EnvironmentSlaBar } from "./sla";
import { SlaKumaDetail } from "../../components/sla-kuma-detail";
import type { SlaResult, SlaEnvironment } from "../../types";
import { environmentControlLabel } from "./admin-control";
import { EnvironmentActions } from "./actions";
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { Skeleton } from "@/components/ui/skeleton";
const EnvironmentTopology = lazy(() => import("./topology"));
import { useParams } from "react-router-dom";

import { campaignUrl, useCampaign } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { AssignmentList, AssignmentDetail } from "../../types";
import { PHASE, scenarioName } from "../../lib/format";
import {
  Page,
  ResourceState,
  Blank,
  Refresh,
  LinkButton,
} from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { DataTable, sortableColumn } from "../../components/data-table";
import type { ColumnDef } from "@tanstack/react-table";

type Assignment = AssignmentList["assignments"][number] & {
  team_name: string;
  scenario_name: string;
  sla_uptime: number | undefined;
  sla_environment?: SlaEnvironment;
  sla_error: boolean;
  sla_end: number;
};

const removedPreparationMessage = "赛题已移除，环境准备已终止。";

function remainingLabel(deadline: string, now: number) {
  const remaining = Date.parse(deadline) - now;
  if (remaining <= 0) return "已到期";
  const minutes = Math.ceil(remaining / 60_000);
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  return `${hours} 小时 ${minutes % 60} 分钟`;
}

const baseColumns = (awaitingOpen: boolean): ColumnDef<Assignment>[] => [
  {
    accessorKey: "team_name",
    header: sortableColumn<Assignment>("队伍"),
    cell: ({ row }) => (
      <span className="block truncate" title={row.original.team_name}>
        {row.original.team_name}
      </span>
    ),
  },
  {
    accessorKey: "scenario_name",
    header: sortableColumn<Assignment>("赛题名称"),
    cell: ({ row }) => (
      <span className="block truncate" title={row.original.scenario_name}>
        {row.original.scenario_name}
      </span>
    ),
  },
  {
    accessorKey: "scenario_revision_id",
    header: sortableColumn<Assignment>("版本"),
    size: 170,
    minSize: 100,
    maxSize: 800,
    cell: ({ row }) => (
      <span
        className="block truncate font-mono text-xs text-muted-foreground"
        title={row.original.scenario_revision_id}
      >
        {row.original.scenario_revision_id}
      </span>
    ),
  },
  {
    id: "phase",
    accessorFn: (row) =>
      row.admin_archived
        ? "admin_archived"
        : row.admin_paused
          ? "admin_paused"
          : row.retired
            ? "retired"
            : row.phase,
    header: "阶段",
    cell: ({ row }) => (
      <Badge
        variant={
          row.original.retired || row.original.admin_paused || awaitingOpen
            ? "secondary"
            : PHASE[row.original.phase].variant
        }
      >
        {environmentControlLabel(row.original) ??
          (row.original.retired
            ? "已移除"
            : awaitingOpen
              ? "待开赛"
              : PHASE[row.original.phase].label)}
      </Badge>
    ),
  },
  {
    id: "outcome",
    accessorFn: (row) => (row.retired ? "" : row.outcome),
    header: "结果",
    cell: ({ row }) =>
      row.original.retired || row.original.admin_paused
        ? "—"
        : awaitingOpen
          ? "待开赛"
          : (row.original.outcome ?? "处理中"),
  },
];
export function EnvironmentPage() {
  const { campaign } = useCampaign();
  const awaitingOpen = campaign.state === "committed";
  const [showRetired, setShowRetired] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, []);
  const resource = useResource(
    `assignments:${campaign.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/assignments`,
      ),
    15000,
  );
  const sla = useResource(
    `environment-sla:${campaign.id}`,
    () =>
      adminApi.get<SlaResult>(
        `/v1/sla?campaign_id=${encodeURIComponent(campaign.id)}&window=24h&step=5m`,
      ),
    30000,
  );
  const rows = useMemo<Assignment[]>(() => {
    const revisions = new Set(campaign.scenarios.map((s) => s.revision_id));
    const environments = new Map(
      sla.data?.environments.map((e) => [e.topology, e]),
    );
    return (resource.data?.assignments ?? []).map((a) => {
      const environment = a.topology_name
        ? environments.get(a.topology_name)
        : undefined;
      const services =
        environment?.services.filter((s) => s.checks?.length) ?? [];
      return {
        ...a,
        retired: a.retired || !revisions.has(a.scenario_revision_id),
        team_name:
          campaign.teams.find((team) => team.id === a.team_id)?.name ||
          a.team_id,
        scenario_name: scenarioName(campaign, a.scenario_revision_id),
        sla_environment: environment,
        sla_error: !!sla.error,
        sla_end: Math.floor((sla.updated ?? Date.now()) / 1000),
        sla_uptime: services.length
          ? services.reduce((n, s) => n + s.uptime, 0) / services.length
          : undefined,
      };
    });
  }, [resource.data, sla.data, sla.error, sla.updated, campaign]);
  const visibleRows = showRetired
    ? rows
    : rows.filter((row) => !row.retired || row.admin_archived);
  const preparation = useMemo(() => {
    const current = rows.filter((row) => !row.retired && !row.admin_paused);
    const active = current.filter((row) => row.active);
    const queued = current.filter(
      (row) => !row.active && row.outcome === null,
    ).length;
    const ready = active.filter((row) => row.phase === "ready").length;
    const timedOut = active.filter(
      (row) =>
        row.phase !== "ready" &&
        (row.failure_class === "timeout" ||
          (!row.outcome &&
            row.phase !== "failed" &&
            Date.parse(row.ready_deadline_at) <= now)),
    ).length;
    const failed = active.filter(
      (row) =>
        row.phase !== "ready" &&
        (row.phase === "failed" || row.outcome === "failed") &&
        row.failure_class !== "timeout",
    ).length;
    const pending = active.filter(
      (row) =>
        row.phase !== "ready" &&
        row.phase !== "failed" &&
        !row.outcome &&
        Date.parse(row.ready_deadline_at) > now,
    );
    const nextDeadline = pending.reduce<string | undefined>(
      (next, row) =>
        !next || Date.parse(row.ready_deadline_at) < Date.parse(next)
          ? row.ready_deadline_at
          : next,
      undefined,
    );
    return {
      ready,
      failed,
      timedOut,
      preparing: pending.length,
      total: current.length,
      queued,
      nextDeadline,
    };
  }, [rows, now]);
  const refreshAssignments = resource.refresh;
  const columns = useMemo<ColumnDef<Assignment>[]>(
    () => [
      ...baseColumns(awaitingOpen),
      {
        accessorKey: "sla_uptime",
        header: sortableColumn<Assignment>("SLA · 24 小时"),
        size: 250,
        sortUndefined: "last",
        cell: ({ row }) =>
          awaitingOpen && !row.original.retired ? (
            <span className="text-muted-foreground">开赛后采样</span>
          ) : row.original.sla_error ? (
            <span className="text-muted-foreground">SLA 加载失败</span>
          ) : (
            <EnvironmentSlaBar
              environment={row.original.sla_environment}
              end={row.original.sla_end}
            />
          ),
      },
      {
        id: "actions",
        enableSorting: false,
        enableColumnFilter: false,
        header: "操作",
        cell: ({ row }) => (
          <EnvironmentActions
            assignment={row.original}
            campaignState={campaign.state}
            id={row.original.assignment_id}
            label={`${row.original.team_name} · ${row.original.scenario_name}`}
            onReset={refreshAssignments}
            canReset={!awaitingOpen}
            retired={row.original.retired}
          />
        ),
      },
    ],
    [awaitingOpen, refreshAssignments, campaign.state],
  );
  return (
    <Page
      title="环境管理"
      description="按队伍、赛题和阶段定位环境问题。环境阶段表示编排状态，健康条汇总近24小时采样，服务明细在环境详情中查看。"
    >
      <ResourceState resource={resource}>
        {campaign.state === "open" && resource.data && (
          <section aria-label="环境准备" className="flex flex-col gap-3">
            <h2 className="text-sm font-medium">环境准备</h2>
            <p className="text-sm text-muted-foreground">
              {campaign.scenarios.length} 道赛题 · {preparation.total}{" "}
              个队伍环境
            </p>
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
              {[
                {
                  label: "已就绪",
                  value: `${preparation.ready} / ${preparation.total}`,
                  tone: "text-ok",
                },
                {
                  label: "准备中",
                  value: preparation.preparing,
                  tone: preparation.preparing ? "text-warn" : "text-foreground",
                },
                {
                  label: "失败",
                  value: preparation.failed,
                  tone: preparation.failed ? "text-bad" : "text-foreground",
                },
                {
                  label: "准备超时",
                  value: preparation.timedOut,
                  tone: preparation.timedOut ? "text-bad" : "text-foreground",
                },
              ].map((metric) => (
                <Card key={metric.label} size="sm" className="min-h-24">
                  <CardHeader>
                    <CardDescription>{metric.label}</CardDescription>
                  </CardHeader>
                  <CardContent className="mt-auto">
                    <strong className={`text-2xl tabular-nums ${metric.tone}`}>
                      {metric.value}
                    </strong>
                  </CardContent>
                </Card>
              ))}
            </div>
            {preparation.nextDeadline && (
              <p className="text-xs text-muted-foreground">
                下一截止{" "}
                {new Date(preparation.nextDeadline).toLocaleString("zh-CN")} ·
                剩余 {remainingLabel(preparation.nextDeadline, now)}
              </p>
            )}
            {preparation.queued > 0 && (
              <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-sm text-muted-foreground">
                {preparation.queued} 个环境等待红队激活。Offensive
                红队首次登录会启动最前面的赛题；其余赛题由红队按需切换。
                蓝队观测不会占用红队运行席位。
              </p>
            )}
          </section>
        )}
        {resource.data && (
          <DataTable
            resizable
            data={visibleRows}
            getRowId={(row) => row.assignment_id}
            columns={columns}
            filters={[
              { id: "team_name", label: "队伍", placeholder: "筛选队伍" },
              {
                id: "scenario_name",
                label: "赛题名称",
                placeholder: "筛选赛题名称",
              },
              {
                id: "phase",
                label: "环境阶段",
                options: [
                  ...Object.entries(PHASE).map(([value, state]) => ({
                    value,
                    label: state.label,
                  })),
                  { value: "admin_paused", label: "管理员暂停" },
                  { value: "admin_archived", label: "管理员归档" },
                  ...(rows.some((row) => row.retired && !row.admin_archived)
                    ? [{ value: "retired", label: "已移除" }]
                    : []),
                ],
              },
              { id: "outcome", label: "结果", placeholder: "筛选结果" },
            ]}
            toolbarActions={
              <>
                {rows.some((row) => row.retired) && (
                  <label className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={showRetired}
                      onCheckedChange={(checked) =>
                        setShowRetired(checked === true)
                      }
                    />
                    显示已移除环境
                  </label>
                )}
                {rows.length === 0 &&
                  ["committed", "open"].includes(campaign.state) && (
                    <LinkButton
                      to={campaignUrl(
                        campaign.id,
                        campaign.teams.length ? "matches" : "participants",
                      )}
                      variant="outline"
                    >
                      {campaign.teams.length
                        ? campaign.mode === "adversarial"
                          ? "新建对局"
                          : "查看对局"
                        : "添加队伍"}
                    </LinkButton>
                  )}
                <Refresh resource={resource} compact label="刷新环境" />
              </>
            }
            emptyTitle={visibleRows.length ? "没有匹配的环境" : "暂无环境"}
            emptyDescription={
              rows.length
                ? undefined
                : campaign.teams.length
                  ? campaign.mode === "adversarial"
                    ? "创建固定红蓝配对后，环境会显示在这里。"
                    : "红队环境记录尚未生成，请检查队伍和赛题配置。"
                  : "先添加队伍。"
            }
          />
        )}
      </ResourceState>
    </Page>
  );
}
export function EnvironmentDetail() {
  const { campaign } = useCampaign();
  const awaitingOpen = campaign.state === "committed";
  const { assignmentId = "" } = useParams();
  const resource = useResource(
    `assignment:${assignmentId}`,
    () =>
      adminApi.get<AssignmentDetail>(
        `/v1/assignments/${encodeURIComponent(assignmentId)}`,
      ),
    15000,
  );
  const sla = useResource(
    `detail-sla:${campaign.id}:${assignmentId}`,
    () =>
      adminApi.get<SlaResult>(
        `/v1/sla?campaign_id=${encodeURIComponent(campaign.id)}&window=24h&step=5m`,
      ),
    30000,
  );
  const detail = resource.data;
  const abandonedByRemoval =
    detail?.retired &&
    !detail.admin_archived &&
    detail.failure_class === "abandoned";
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, []);
  const events = [...(detail?.events ?? [])].sort(
    (a, b) => Date.parse(b.occurred_at) - Date.parse(a.occurred_at),
  );
  const latestFailure = events.find((event) => event.to_phase === "failed");
  return (
    <Page
      title="环境详情"
      description={
        detail && detail.campaign_id === campaign.id
          ? scenarioName(campaign, detail.scenario_revision_id)
          : campaign.name
      }
      actions={<Refresh resource={resource} compact label="刷新环境详情" />}
    >
      <ResourceState resource={resource}>
        {detail &&
          (detail.campaign_id !== campaign.id ? (
            <Blank title="该环境不属于当前比赛" />
          ) : (
            <>
              <Card size="sm">
                <CardHeader>
                  <CardTitle>
                    {environmentControlLabel(detail) ??
                      (detail.retired ? "历史环境" : "当前状态")}
                  </CardTitle>
                  <CardDescription>
                    {campaign.teams.find((t) => t.id === detail.team_id)
                      ?.name || detail.team_id}{" "}
                    · {detail.assignment_id}
                  </CardDescription>
                </CardHeader>
                <CardContent className="flex flex-wrap items-center gap-x-5 gap-y-2">
                  {awaitingOpen && !detail.retired ? (
                    <>
                      <Badge variant="secondary">待开赛</Badge>
                      <span className="text-muted-foreground">
                        {campaign.mode === "offensive"
                          ? "开赛后等待红队首次登录并激活环境"
                          : "开赛后将收敛已分配的环境"}
                      </span>
                    </>
                  ) : (
                    <>
                      <Badge
                        variant={
                          detail.retired
                            ? "secondary"
                            : PHASE[detail.phase]?.variant
                        }
                      >
                        {detail.retired
                          ? "已移除"
                          : (PHASE[detail.phase]?.label ?? detail.phase)}
                      </Badge>
                      <span className="text-sm text-muted-foreground">
                        Sysbox 阶段：
                        {detail.retired && detail.phase === "queued"
                          ? "未启动"
                          : (PHASE[detail.phase]?.label ?? detail.phase)}
                      </span>
                      <span className="text-sm text-muted-foreground">
                        {detail.retired ? "历史结果：" : "收敛结果："}
                        {detail.outcome === "ready"
                          ? "已就绪"
                          : detail.outcome === "failed"
                            ? abandonedByRemoval
                              ? "已终止"
                              : "失败"
                            : detail.outcome === "destroyed"
                              ? "已回收"
                              : detail.retired
                                ? "—"
                                : "处理中"}
                      </span>
                      {!detail.retired && !detail.outcome && (
                        <span className="text-sm text-muted-foreground">
                          准备截止{" "}
                          {new Date(detail.ready_deadline_at).toLocaleString(
                            "zh-CN",
                          )}{" "}
                          · {remainingLabel(detail.ready_deadline_at, now)}
                        </span>
                      )}
                      {abandonedByRemoval ? (
                        <span className="text-muted-foreground">
                          {removedPreparationMessage}
                        </span>
                      ) : (
                        detail.failure_message && (
                          <span className="text-destructive">
                            {errorMessage(new Error(detail.failure_message))}
                          </span>
                        )
                      )}
                      {latestFailure &&
                        !detail.failure_message &&
                        !abandonedByRemoval && (
                          <span className="text-destructive">
                            最近失败：
                            {errorMessage(new Error(latestFailure.message))}
                          </span>
                        )}
                    </>
                  )}
                </CardContent>
              </Card>
              {!detail.retired &&
                !detail.admin_paused &&
                detail.phase === "queued" && (
                  <Alert>
                    <AlertTitle>环境尚未启动</AlertTitle>
                    <AlertDescription>
                      赛题环境记录已创建，红队尚未激活这道题。Offensive
                      红队首次登录会按题目顺序启动环境；
                      后续可在选手工作区切换到此题。蓝队观测不会占用运行席位。
                    </AlertDescription>
                  </Alert>
                )}
              {(detail.retired || detail.phase !== "queued") && (
                <ResetRequests
                  key={assignmentId}
                  assignmentId={assignmentId}
                  readOnly={detail.retired || detail.admin_paused}
                />
              )}
              {(detail.retired || detail.phase !== "queued") && (
                <EnvironmentRuntime
                  key={`runtime:${assignmentId}`}
                  assignmentId={assignmentId}
                />
              )}
              {awaitingOpen && !detail.retired ? (
                <Blank
                  title="环境待开赛"
                  description="比赛开赛后将开始部署，并展示 SLA、资源用量和拓扑状态。"
                />
              ) : (
                <>
                  <ResourceState resource={sla}>
                    {sla.data &&
                      (sla.data.environments.find(
                        (e) => e.topology === detail.topology?.name,
                      ) ? (
                        <SlaKumaDetail
                          title="服务可用性"
                          environment={sla.data.environments.find(
                            (e) => e.topology === detail.topology?.name,
                          )!}
                          windowSeconds={86400}
                        />
                      ) : (
                        <Blank title="当前环境暂无 SLA 采样" />
                      ))}
                  </ResourceState>
                  <EnvironmentResources
                    campaignId={campaign.id}
                    assignmentId={assignmentId}
                  />
                  <EnvironmentInventory assignmentId={assignmentId} />
                </>
              )}
              <Card>
                <CardHeader>
                  <CardTitle>环境拓扑</CardTitle>
                  <CardDescription>
                    当前节点和地址；暂无网络连线数据。
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  {detail.topology?.nodes.length ? (
                    <Suspense fallback={<Skeleton className="h-80" />}>
                      <EnvironmentTopology topology={detail.topology} />
                    </Suspense>
                  ) : (
                    <Blank
                      title="暂无拓扑节点"
                      description="环境尚未创建或已回收时，不会显示节点。"
                    />
                  )}
                </CardContent>
              </Card>
              <div className="grid items-start gap-4 lg:grid-cols-2">
                <Card>
                  <CardHeader>
                    <CardTitle>Sysbox 当前条件</CardTitle>
                    <CardDescription>
                      最近观测到的健康与收敛条件。
                    </CardDescription>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-3">
                    {(detail.conditions ?? []).length ? (
                      detail.conditions.map((c, i) => (
                        <div
                          key={`${c.type}:${i}`}
                          className="flex flex-col gap-1"
                        >
                          <div className="flex items-center gap-2">
                            <span className="font-medium">{c.type}</span>
                            <Badge
                              variant={
                                c.status === "True" ? "secondary" : "outline"
                              }
                            >
                              {c.status}
                            </Badge>
                          </div>
                          <span className="text-sm text-muted-foreground">
                            {c.reason}
                          </span>
                          <p className="break-words text-sm">{c.message}</p>
                          {c.failed_checks?.length > 0 && (
                            <ul className="list-inside list-disc text-sm text-destructive">
                              {c.failed_checks.map((check) => (
                                <li key={check}>{check}</li>
                              ))}
                            </ul>
                          )}
                        </div>
                      ))
                    ) : (
                      <p className="py-6 text-center text-sm text-muted-foreground">
                        暂无状态条件
                      </p>
                    )}
                  </CardContent>
                </Card>
                <Card>
                  <CardHeader>
                    <CardTitle>生命周期时间线</CardTitle>
                    <CardDescription>
                      最近的状态变化，最新事件在前。
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {events.length ? (
                      <ol aria-label="生命周期时间线" className="flex flex-col">
                        {events.map((event, i) => (
                          <li
                            key={`${event.occurred_at}:${i}`}
                            className="relative ml-1 border-l pb-5 pl-5 last:border-transparent last:pb-0"
                          >
                            <span
                              className="absolute -left-1 top-1 size-2 rounded-full bg-primary"
                              aria-hidden="true"
                            />
                            <div className="flex flex-wrap items-center gap-2">
                              <Badge
                                variant={
                                  event.to_phase === "failed" &&
                                  !(
                                    detail.retired &&
                                    event.reason === "abandoned"
                                  )
                                    ? "destructive"
                                    : "secondary"
                                }
                              >
                                {detail.retired && event.reason === "abandoned"
                                  ? "已终止"
                                  : (PHASE[event.to_phase as keyof typeof PHASE]
                                      ?.label ?? event.to_phase)}
                              </Badge>
                              <time
                                dateTime={event.occurred_at}
                                className="text-xs text-muted-foreground"
                              >
                                {new Date(event.occurred_at).toLocaleString(
                                  "zh-CN",
                                )}
                              </time>
                            </div>
                            <p className="mt-2 text-sm font-medium">
                              {detail.retired && event.reason === "abandoned"
                                ? "准备终止"
                                : event.reason || "状态更新"}
                            </p>
                            <p className="break-words text-sm">
                              {detail.retired && event.reason === "abandoned"
                                ? removedPreparationMessage
                                : event.message}
                            </p>
                            <p className="mt-1 text-xs text-muted-foreground">
                              {event.actor || "收敛器"} ·{" "}
                              {event.from_phase || "初始"} → {event.to_phase}
                            </p>
                          </li>
                        ))}
                      </ol>
                    ) : (
                      <p className="py-6 text-center text-sm text-muted-foreground">
                        暂无生命周期事件
                      </p>
                    )}
                  </CardContent>
                </Card>
              </div>
            </>
          ))}
      </ResourceState>
    </Page>
  );
}
