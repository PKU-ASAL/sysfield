import { Button } from "@/components/ui/button";
import { fmtTime } from "../../lib/format";
import EnvironmentResources from "../environments/resources";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { CampaignList } from "../../types";
import { Badge } from "@/components/ui/badge";
import { Page, ResourceState } from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";

interface ObservationHealth {
  enabled: boolean;
  source_ready: boolean;
  source_reason?: string;
  source_checked_at?: string;
  archive_bytes: number;
  archive_quota_bytes: number;
  filesystem_available_bytes: number;
  time_to_full_seconds?: number | null;
  seal_failed: boolean;
  compression_queued: number;
  compression_leased: number;
  compression_failed: number;
  catalog_sealed: number;
  catalog_compressed: number;
}
function observationInterval(data: ObservationHealth | undefined) {
  return data?.enabled === false ? 0 : 15000;
}
function bytes(value: number) {
  if (value < 1024 ** 2) return `${Math.round(value / 1024)} KiB`;
  return `${(value / 1024 ** 3).toFixed(2)} GiB`;
}
function healthLabel(h: ObservationHealth) {
  if (!h.source_ready) return "采集停止";
  if (h.source_reason === "archive_near_capacity") return "容量接近上限";
  if (h.seal_failed || h.compression_failed > 0) return "维护有错误";
  return "正常";
}
export function PlatformOverviewPage() {
  const metrics = useResource(
    "platform-resources",
    () => adminApi.get<Record<string, number | null>>("/v1/platform/resources"),
    30000,
  );
  const observation = useResource(
    "platform-observation-health",
    () => adminApi.get<ObservationHealth>("/v1/platform/observation-health"),
    observationInterval,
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
    <Page title="平台概况" description="比赛平台运行摘要与管理入口。">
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
      {observation.data?.enabled === false ? (
        <Card>
          <CardHeader>
            <CardTitle>观测归档</CardTitle>
            <CardDescription>本实例未启用观测采集</CardDescription>
          </CardHeader>
        </Card>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">
              健康数据最后获取：
              {observation.updated
                ? fmtTime(new Date(observation.updated).toISOString())
                : "尚未成功获取"}
              （每 15 秒刷新）
            </p>
            <Button
              variant="outline"
              size="sm"
              disabled={observation.refreshing}
              onClick={observation.refresh}
            >
              刷新观测健康
            </Button>
          </div>
          {observation.error && (
            <p role="status" className="text-sm text-destructive">
              观测采集已启用，但健康查询失败。
              {observation.updated
                ? "下方保留最后一次成功获取的数据。"
                : "尚未成功获取健康数据。"}
            </p>
          )}
          <ResourceState resource={observation}>
            {observation.data && (
              <Card>
                <CardHeader className="flex flex-row items-center justify-between gap-4">
                  <div>
                    <CardTitle>观测归档</CardTitle>
                    <CardDescription>
                      采集源、容量和本地压缩维护状态
                    </CardDescription>
                  </div>
                  <Badge
                    variant={
                      observation.data.source_ready &&
                      !observation.data.seal_failed &&
                      observation.data.compression_failed === 0
                        ? "secondary"
                        : "destructive"
                    }
                  >
                    {healthLabel(observation.data)}
                  </Badge>
                </CardHeader>
                <CardContent className="grid gap-4 sm:grid-cols-3">
                  <div>
                    <p className="text-xs text-muted-foreground">
                      归档占用 / 配额
                    </p>
                    <strong>
                      {bytes(observation.data.archive_bytes)} /{" "}
                      {bytes(observation.data.archive_quota_bytes)}
                    </strong>
                  </div>
                  <div>
                    <p className="text-xs text-muted-foreground">
                      文件系统可用
                    </p>
                    <strong>
                      {bytes(observation.data.filesystem_available_bytes)}
                    </strong>
                  </div>
                  <div>
                    <p className="text-xs text-muted-foreground">压缩任务</p>
                    <strong>
                      {observation.data.compression_queued} 排队 ·{" "}
                      {observation.data.compression_leased} 执行
                    </strong>
                  </div>
                  <div>
                    <p className="text-xs text-muted-foreground">
                      封存段 / 压缩段
                    </p>
                    <strong>
                      {observation.data.catalog_sealed} /{" "}
                      {observation.data.catalog_compressed}
                    </strong>
                  </div>
                  <div>
                    <p className="text-xs text-muted-foreground">封存失败</p>
                    <strong>
                      {observation.data.seal_failed ? "有" : "无"}
                    </strong>
                  </div>
                  <div>
                    <p className="text-xs text-muted-foreground">压缩失败</p>
                    <strong>{observation.data.compression_failed}</strong>
                  </div>
                </CardContent>
                <p className="px-6 pb-2 text-xs text-muted-foreground">
                  采集源检查时间：{fmtTime(observation.data.source_checked_at)}
                </p>
                <p className="px-6 pb-4 text-sm">
                  {observation.data.time_to_full_seconds != null &&
                  Number.isFinite(observation.data.time_to_full_seconds) &&
                  observation.data.time_to_full_seconds >= 0
                    ? `预计剩余 ${Math.ceil(observation.data.time_to_full_seconds / 60)} 分钟达到容量上限（按当前写入速率估算）`
                    : "容量耗尽时间暂无可靠估算"}
                </p>
                {observation.data.source_reason && (
                  <p className="px-6 pb-4 text-xs text-muted-foreground">
                    状态原因：{observation.data.source_reason}
                  </p>
                )}
              </Card>
            )}
          </ResourceState>
        </>
      )}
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
    </Page>
  );
}
