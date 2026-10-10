import ResourceHistory from "./resource-history";
import { useMemo, useState } from "react";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Choice, ResourceState, Refresh } from "../../components/page";
import { DataTable } from "../../components/data-table";
interface Usage {
  host_id: string;
  campaign_id: string;
  team_id: string;
  assignment_id: string;
  generation: string;
  node: string;
  cpu_cores: number | null;
  memory_bytes: number | null;
  memory_limit_bytes: number | null;
  sample_success: boolean;
}
const memory = (n: number | null) =>
  n == null ? "暂无采样" : `${(n / 1024 / 1024).toFixed(1)} MiB`;
export default function EnvironmentResources({
  campaignId,
  assignmentId,
}: {
  campaignId?: string;
  assignmentId?: string;
}) {
  const r = useResource(
    `resources:${campaignId ?? "all"}`,
    () =>
      adminApi.get<{ nodes: Usage[] }>(
        `/v1/platform/resource-usage${campaignId ? `?campaign_id=${encodeURIComponent(campaignId)}` : ""}`,
      ),
    30000,
  );
  const [group, setGroup] = useState("node");
  const rows = useMemo(() => {
    const nodes = (r.data?.nodes ?? []).filter(
      (n) => !assignmentId || n.assignment_id === assignmentId,
    );
    if (group === "node") return nodes;
    const groups = new Map<string, Usage>();
    for (const n of nodes) {
      const key = JSON.stringify([
        n.campaign_id,
        n.team_id,
        group === "environment" ? n.assignment_id : "",
      ]);
      const old = groups.get(key);
      if (!old) {
        groups.set(key, {
          ...n,
          node: group === "team" ? n.team_id : n.assignment_id,
        });
        continue;
      }
      old.cpu_cores =
        old.cpu_cores == null || n.cpu_cores == null
          ? null
          : old.cpu_cores + n.cpu_cores;
      old.memory_bytes =
        old.memory_bytes == null || n.memory_bytes == null
          ? null
          : old.memory_bytes + n.memory_bytes;
      old.memory_limit_bytes =
        old.memory_limit_bytes == null || n.memory_limit_bytes == null
          ? null
          : old.memory_limit_bytes + n.memory_limit_bytes;
      old.sample_success = old.sample_success && n.sample_success;
    }
    return [...groups.values()];
  }, [r.data, group, assignmentId]);
  return (
    <div className="flex flex-col gap-4">
      <ResourceHistory campaignId={campaignId} assignmentId={assignmentId} />
      <Card>
        <CardHeader>
          <CardTitle>资源用量</CardTitle>
          <CardDescription>
            {assignmentId
              ? "节点 CPU 与内存实时采样。"
              : "Docker 节点实时采样。CPU 为最近5分钟消耗核数，内存为工作集；首次 CPU 采样需等待两轮。"}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex items-center justify-between">
            {!assignmentId && (
              <Choice
                label="汇总维度"
                value={group}
                onChange={setGroup}
                options={[
                  { value: "node", label: "节点" },
                  { value: "environment", label: "环境" },
                  { value: "team", label: "队伍" },
                ]}
              />
            )}
            <Refresh
              resource={r}
              compact={!!assignmentId}
              label="刷新资源用量"
            />
          </div>
          <ResourceState resource={r}>
            {assignmentId && rows.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">
                暂无资源采样
              </p>
            ) : (
              <DataTable
                data={rows}
                minTableWidth={assignmentId ? 560 : undefined}
                emptyTitle="暂无资源采样"
                emptyDescription="仅展示已采集的 Docker 节点；其他运行时暂不支持。"
                columns={[
                  ...(!assignmentId
                    ? [
                        { accessorKey: "campaign_id", header: "比赛" },
                        { accessorKey: "team_id", header: "队伍" },
                      ]
                    : []),
                  {
                    accessorKey: "node",
                    header: group === "node" ? "节点" : "汇总对象",
                  },
                  {
                    accessorKey: "cpu_cores",
                    header: "CPU 核数",
                    cell: ({ row }) =>
                      row.original.cpu_cores?.toFixed(3) ?? "暂无采样",
                  },
                  {
                    accessorKey: "memory_bytes",
                    header: "内存工作集",
                    cell: ({ row }) => memory(row.original.memory_bytes),
                  },
                  {
                    accessorKey: "memory_limit_bytes",
                    header: "内存上限",
                    cell: ({ row }) => memory(row.original.memory_limit_bytes),
                  },
                  {
                    accessorKey: "sample_success",
                    header: "采样",
                    cell: ({ row }) =>
                      row.original.sample_success ? "正常" : "部分缺失",
                  },
                ]}
              />
            )}
          </ResourceState>
        </CardContent>
      </Card>
    </div>
  );
}
