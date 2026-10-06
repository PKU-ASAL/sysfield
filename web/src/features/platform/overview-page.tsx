import EnvironmentResources from "../environments/resources";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { CampaignList } from "../../types";
import { LinkButton, ResourceState } from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";

export function PlatformOverviewPage() {
  const metrics = useResource(
    "platform-resources",
    () => adminApi.get<Record<string, number | null>>("/v1/platform/resources"),
    30000,
  );
  const campaigns = useResource("platform-dashboard-campaigns", () =>
    adminApi.get<CampaignList>("/v1/campaigns"),
  );
  const rows = campaigns.data?.campaigns ?? [];
  const counts = {
    total: rows.length,
    open: rows.filter((c) => c.state === "open").length,
    archived: rows.filter((c) => c.state === "archived").length,
  };
  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">平台概况</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          比赛平台运行摘要与管理入口。
        </p>
      </div>
      <EnvironmentResources />
      <ResourceState resource={metrics}>
        <div className="grid gap-4 sm:grid-cols-3">
          {[
            ["CPU 使用率", "cpu_percent"],
            ["内存使用率", "memory_percent"],
            ["整体 SLA · 最近 1 小时", "sla_percent"],
          ].map(([label, key]) => (
            <Card key={key}>
              <CardHeader>
                <CardDescription>{label}</CardDescription>
              </CardHeader>
              <CardContent>
                <strong className="text-2xl tabular-nums">
                  {metrics.data?.[key] == null
                    ? "暂无采样"
                    : `${metrics.data[key]!.toFixed(1)}%`}
                </strong>
                <p className="mt-2 text-xs text-muted-foreground">
                  {key === "sla_percent"
                    ? "服务探测可用率"
                    : "节点指标 · 需要 Node Exporter"}
                </p>
              </CardContent>
            </Card>
          ))}
        </div>
      </ResourceState>
      <ResourceState resource={campaigns}>
        <div className="grid gap-4 sm:grid-cols-3">
          {[
            ["比赛总数", counts.total],
            ["进行中", counts.open],
            ["已归档", counts.archived],
          ].map(([label, value]) => (
            <Card key={label} size="sm">
              <CardHeader>
                <CardDescription>{label}</CardDescription>
              </CardHeader>
              <CardContent>
                <strong className="text-3xl tabular-nums">{value}</strong>
              </CardContent>
            </Card>
          ))}
        </div>
      </ResourceState>
      <Card>
        <CardHeader>
          <CardTitle>比赛管理</CardTitle>
          <CardDescription>
            进入比赛配置、队伍、环境和日志工作区。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <LinkButton to="/admin/campaigns" variant="outline">
            查看全部比赛
          </LinkButton>
        </CardContent>
      </Card>
    </div>
  );
}
