import { Link } from "react-router-dom";
import { useCampaign } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { AssignmentList } from "../../types";
import { PHASE } from "../../lib/format";
import { Page, ResourceState, Blank, Refresh } from "../../components/page";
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
  return (
    <Page
      title="环境详情"
      description={`查看 ${campaign.name} 的单个环境生命周期.`}
    >
      <Blank
        title="环境详情数据正在接入"
        description="返回环境列表继续查看其他环境."
      />
    </Page>
  );
}
