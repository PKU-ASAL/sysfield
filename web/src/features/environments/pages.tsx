import { Link, useParams } from "react-router-dom";
import { useCampaign } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { AssignmentList, AssignmentDetail } from "../../types";
import { PHASE } from "../../lib/format";
import { Page, ResourceState, Blank, Refresh } from "../../components/page";
import { Card, CardHeader, CardTitle, CardDescription, CardContent } from "../../components/ui/card";
import { Badge } from "../../components/ui/badge";
import { DataTable, sortableColumn } from "../../components/data-table";
import type { ColumnDef } from "@tanstack/react-table";

type Assignment = AssignmentList["assignments"][number];
const columns: ColumnDef<Assignment>[] = [
  { accessorKey: "team_id", header: sortableColumn<Assignment>("队伍") },
  {
    accessorKey: "scenario_revision_id",
    header: sortableColumn<Assignment>("赛题"),
    cell: ({ row }) => (
      <span className="font-mono text-xs text-muted-foreground">
        {row.original.scenario_revision_id}
      </span>
    ),
  },
  {
    accessorKey: "phase",
    header: "阶段",
    cell: ({ row }) => (
      <Badge variant={PHASE[row.original.phase].variant}>
        {PHASE[row.original.phase].label}
      </Badge>
    ),
  },
  {
    accessorKey: "outcome",
    header: "结果",
    cell: ({ row }) => row.original.outcome ?? "处理中",
  },
  {
    id: "actions",
    enableSorting: false,
    enableColumnFilter: false,
    header: "详情",
    cell: ({ row }) => (
      <Link
        className="text-primary hover:underline"
        to={row.original.assignment_id}
      >
        查看
      </Link>
    ),
  },
];
export function EnvironmentPage() {
  const { campaign } = useCampaign();
  const resource = useResource(
    `assignments:${campaign.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/assignments`,
      ),
    15000,
  );
  return (
    <Page
      title="环境管理"
      description="按队伍、赛题和阶段定位环境问题。环境阶段表示编排状态，业务服务状态请查看服务状态页."
    >
      <div className="flex justify-end">
        <Refresh resource={resource} />
      </div>
      <ResourceState resource={resource}>
        {resource.data?.assignments.length ? (
          <DataTable
            data={resource.data.assignments}
            columns={columns}
            filters={[
              { id: "team_id", label: "队伍", placeholder: "筛选队伍" },
              {
                id: "scenario_revision_id",
                label: "赛题",
                placeholder: "筛选赛题",
              },
              {
                id: "phase",
                label: "环境阶段",
                options: Object.entries(PHASE).map(([value, state]) => ({
                  value,
                  label: state.label,
                })),
              },
              { id: "outcome", label: "结果", placeholder: "筛选结果" },
            ]}
            emptyTitle="没有匹配的环境"
          />
        ) : (
          <Blank title="暂无环境" description="环境创建后会显示在这里." />
        )}
      </ResourceState>
    </Page>
  );
}
export function EnvironmentDetail() {
  const { campaign } = useCampaign();
  const { assignmentId = "" } = useParams();
  const resource = useResource(`assignment:${assignmentId}`, () => adminApi.get<AssignmentDetail>(`/v1/assignments/${encodeURIComponent(assignmentId)}`));
  return (
    <Page
      title="环境详情"
      description={`查看 ${campaign.name} 的单个环境生命周期.`}
    >
      <ResourceState resource={resource}>{resource.data && <div className="grid gap-4 lg:grid-cols-2"><Card className="lg:col-span-2"><CardHeader><CardTitle>环境状态</CardTitle><CardDescription>{resource.data.team_id} · {resource.data.scenario_revision_id}</CardDescription></CardHeader><CardContent className="flex flex-wrap gap-3"><Badge variant={PHASE[resource.data.phase].variant}>{PHASE[resource.data.phase].label}</Badge><span className="text-sm text-muted-foreground">结果：{resource.data.outcome ?? "处理中"}</span>{resource.data.failure_message && <span className="text-sm text-destructive">{resource.data.failure_message}</span>}</CardContent></Card><Card><CardHeader><CardTitle>当前条件</CardTitle></CardHeader><CardContent className="space-y-3">{resource.data.conditions.length ? resource.data.conditions.map((condition) => <div key={`${condition.type}:${condition.reason}`} className="rounded-lg border p-3"><div className="font-medium">{condition.type} · {condition.status}</div><div className="text-sm text-muted-foreground">{condition.reason} {condition.message}</div></div>) : <Blank title="暂无状态条件" />}</CardContent></Card><Card><CardHeader><CardTitle>生命周期事件</CardTitle></CardHeader><CardContent className="space-y-3">{resource.data.events.length ? resource.data.events.map((event, index) => <div key={`${event.occurred_at}:${index}`} className="border-l-2 pl-3"><div className="text-sm font-medium">{event.from_phase} → {event.to_phase}</div><div className="text-xs text-muted-foreground">{new Date(event.occurred_at).toLocaleString("zh-CN")} · {event.reason}</div><div className="text-sm">{event.message}</div></div>) : <Blank title="暂无生命周期事件" />}</CardContent></Card></div>}</ResourceState>
    </Page>
  );
}
