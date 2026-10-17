import { useMemo, useState } from "react";
import { Tabs } from "@base-ui/react/tabs";
import {
  Area,
  Line,
  ReferenceLine,
  ComposedChart,
  CartesianGrid,
  XAxis,
  YAxis,
} from "recharts";
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
} from "../../components/ui/chart";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Choice, ResourceState, Blank } from "../../components/page";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
interface Point {
  timestamp: number;
  cpu: number | null;
  memory: number | null;
  nodes: number | null;
  environments: number | null;
  coverage: number | null;
}
const format = (v: number | null | undefined) =>
  v == null ? "暂无采样" : v.toFixed(2);
export default function ResourceHistory({
  campaignId,
  assignmentId,
}: {
  campaignId?: string;
  assignmentId?: string;
}) {
  const [hours, setHours] = useState("1");
  const [startDate, setStartDate] = useState("");
  const [endDate, setEndDate] = useState("");
  const [team, setTeam] = useState("");
  const [metric, setMetric] = useState("cpu");
  const r = useResource(
    `history:${campaignId}:${assignmentId}:${hours}:${startDate}:${endDate}:${team}`,
    () => {
      const end =
        hours === "custom" && endDate
          ? new Date(endDate)
          : new Date(Math.floor(Date.now() / 30000) * 30000);
      const start =
        hours === "custom" && startDate
          ? new Date(startDate)
          : new Date(
              end.getTime() -
                (hours === "custom" ? 1 : Number(hours)) * 3600000,
            );
      const q = new URLSearchParams({
        start: start.toISOString(),
        end: end.toISOString(),
      });
      if (campaignId) q.set("campaign_id", campaignId);
      if (assignmentId) q.set("assignment_id", assignmentId);
      if (team.trim()) q.set("team_id", team.trim());
      return adminApi.get<{
        points: Point[];
        step_seconds: number;
        contributors: {
          team_id: string;
          assignment_id: string;
          node: string;
          cpu: number;
        }[];
      }>(`/v1/platform/resource-history?${q}`);
    },
    30000,
  );
  const events = useResource(
    `resource-events:${assignmentId ?? "none"}`,
    () =>
      assignmentId
        ? adminApi.get<{ events: { occurred_at: string; reason: string }[] }>(
            `/v1/assignments/${encodeURIComponent(assignmentId)}`,
          )
        : Promise.resolve({ events: [] }),
    30000,
  );
  const key = metric === "memory" ? "memory" : "cpu";
  const stats = useMemo(() => {
    const points = r.data?.points ?? [];
    const values = points
      .map((p) => p[key])
      .filter((v): v is number => v != null)
      .sort((a, b) => a - b);
    const peak = points.reduce<Point | undefined>(
      (best, p) =>
        p[key] != null && (!best || p[key]! > best[key]!) ? p : best,
      undefined,
    );
    return {
      values,
      peak,
      avg: values.length
        ? values.reduce((a, b) => a + b, 0) / values.length
        : null,
      p95: values.length ? values[Math.ceil(values.length * 0.95) - 1] : null,
    };
  }, [r.data, key]);
  const last = r.data?.points[r.data.points.length - 1];
  const showSummary =
    !assignmentId ||
    [last?.cpu, last?.memory, last?.environments, last?.coverage].some(
      (value) => value != null,
    );
  return (
    <Card>
      <CardHeader>
        <CardTitle>资源分析</CardTitle>
        <CardDescription>
          {assignmentId
            ? "CPU、内存与并发的历史采样；空缺不补零。"
            : "按时刻汇总后计算峰值；CPU 使用1分钟速率，历史保留30秒分辨率，空缺不补零。"}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {showSummary && (
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {[
              ["当前 CPU · 核", format(last?.cpu)],
              ["当前内存 · GiB", format(last?.memory)],
              ["已采样环境", last?.environments ?? "暂无采样"],
              [
                "已发现节点采样覆盖",
                last?.coverage == null
                  ? "暂无采样"
                  : `${last.coverage.toFixed(1)}%`,
              ],
            ].map(([label, value]) => (
              <div
                key={label}
                className="min-w-0 border-l border-border py-1 pl-3 first:border-l-0 first:pl-0"
              >
                <p className="text-xs text-muted-foreground">{label}</p>
                <p className="mt-1 text-lg font-semibold tabular-nums">
                  {value}
                </p>
              </div>
            ))}
          </div>
        )}
        <Tabs.Root value={metric} onValueChange={(v) => setMetric(String(v))}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Tabs.List
              className="inline-flex gap-1 rounded-lg bg-muted p-1"
              aria-label="资源指标"
            >
              {[
                ["cpu", "CPU"],
                ["memory", "内存"],
                ["concurrency", "并发"],
                ["spikes", "峰值分析"],
              ].map(([value, label]) => (
                <Tabs.Tab
                  key={value}
                  value={value}
                  className="rounded-md px-3 py-1 text-sm text-muted-foreground data-active:bg-background data-active:text-foreground data-active:shadow-sm"
                >
                  {label}
                </Tabs.Tab>
              ))}
            </Tabs.List>
            <Choice
              label="资源时间范围"
              value={hours}
              onChange={setHours}
              options={[
                { value: "1", label: "最近1小时" },
                { value: "6", label: "最近6小时" },
                { value: "24", label: "最近24小时" },
                { value: "custom", label: "自定义（最多24h）" },
              ]}
            />
          </div>
          {hours === "custom" && (
            <div className="my-3 flex gap-2">
              <Input
                aria-label="开始时间"
                type="datetime-local"
                value={startDate}
                onChange={(e) => setStartDate(e.target.value)}
              />
              <Input
                aria-label="结束时间"
                type="datetime-local"
                value={endDate}
                onChange={(e) => setEndDate(e.target.value)}
              />
            </div>
          )}
          {!assignmentId && (
            <Input
              className="mt-3 max-w-xs"
              aria-label="资源队伍筛选"
              placeholder="按队伍标识筛选"
              value={team}
              onChange={(e) => setTeam(e.target.value)}
            />
          )}
          {[
            ["cpu", "CPU 消耗 · 核"],
            ["memory", "内存工作集 · GiB"],
            ["concurrency", "采样环境与节点数"],
            ["spikes", "CPU 峰值分析"],
          ].map(([tab, label]) => (
            <Tabs.Panel key={tab} value={tab} className="pt-4">
              <ResourceState resource={r}>
                {r.data?.points.some(
                  (p) => p.cpu != null || p.memory != null,
                ) ? (
                  <>
                    <ChartContainer
                      className="h-64 w-full"
                      config={{
                        cpu: { label: "CPU 核数", color: "var(--chart-1)" },
                        memory: { label: "内存 GiB", color: "var(--chart-2)" },
                        nodes: { label: "节点", color: "var(--chart-3)" },
                        environments: {
                          label: "环境",
                          color: "var(--chart-1)",
                        },
                      }}
                    >
                      <ComposedChart data={r.data.points} accessibilityLayer>
                        <CartesianGrid vertical={false} />
                        <XAxis
                          dataKey="timestamp"
                          tickFormatter={(v) =>
                            new Date(v * 1000).toLocaleTimeString("zh-CN", {
                              hour: "2-digit",
                              minute: "2-digit",
                            })
                          }
                          minTickGap={40}
                        />
                        <YAxis width={50} />
                        <ChartTooltip
                          content={
                            <ChartTooltipContent
                              labelFormatter={(_, payload) =>
                                new Date(
                                  payload[0].payload.timestamp * 1000,
                                ).toLocaleString("zh-CN")
                              }
                            />
                          }
                        />
                        {tab === "concurrency" ? (
                          <>
                            <Line
                              dataKey="environments"
                              type="stepAfter"
                              dot={false}
                              stroke="var(--color-environments)"
                            />
                            <Line
                              dataKey="nodes"
                              type="stepAfter"
                              dot={false}
                              stroke="var(--color-nodes)"
                            />
                          </>
                        ) : (
                          <Area
                            dataKey={tab === "memory" ? "memory" : "cpu"}
                            type="linear"
                            connectNulls={false}
                            fill={
                              tab === "memory"
                                ? "var(--color-memory)"
                                : "var(--color-cpu)"
                            }
                            fillOpacity={0.12}
                            stroke={
                              tab === "memory"
                                ? "var(--color-memory)"
                                : "var(--color-cpu)"
                            }
                          />
                        )}
                        {(events.data?.events ?? [])
                          .filter(
                            (e) =>
                              ["create", "rebuild", "reset"].includes(
                                e.reason,
                              ) &&
                              Date.parse(e.occurred_at) / 1000 >=
                                (r.data?.points[0]?.timestamp ?? Infinity),
                          )
                          .map((e, i) => (
                            <ReferenceLine
                              key={`${e.occurred_at}:${i}`}
                              x={
                                Math.floor(Date.parse(e.occurred_at) / 30000) *
                                30
                              }
                              stroke="var(--muted-foreground)"
                              strokeDasharray="3 3"
                              label={e.reason}
                            />
                          ))}
                      </ComposedChart>
                    </ChartContainer>
                    <p className="mt-2 text-xs text-muted-foreground">
                      {label}
                      {tab !== "concurrency" &&
                        ` · 平均 ${format(stats.avg)} · P95 ${format(stats.p95)} · 最大 ${format(stats.peak?.[key])}`}
                    </p>
                    {tab === "spikes" && stats.peak && (
                      <p className="mt-2 text-sm">
                        峰值时刻：
                        {new Date(stats.peak.timestamp * 1000).toLocaleString(
                          "zh-CN",
                        )}
                        ；同时采样环境 {stats.peak.environments ?? "未知"}{" "}
                        个，节点 {stats.peak.nodes ?? "未知"} 个，内存{" "}
                        {format(stats.peak.memory)} GiB。
                      </p>
                    )}
                    {tab === "spikes" && (
                      <div className="mt-4 flex flex-col gap-2">
                        <h3 className="text-sm font-medium">
                          CPU 峰值时刻 · Top 节点
                        </h3>
                        {r.data.contributors?.map((n) => (
                          <div
                            key={`${n.assignment_id}:${n.node}`}
                            className="flex flex-wrap justify-between gap-2 border-b py-2 text-sm"
                          >
                            <span>
                              {n.team_id} · {n.node} · {n.assignment_id}
                            </span>
                            <span className="tabular-nums">
                              {n.cpu.toFixed(3)} 核
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                  </>
                ) : (
                  <Blank
                    title="暂无历史采样"
                    description="首次 CPU 速率需要至少两轮采样。"
                  />
                )}
              </ResourceState>
            </Tabs.Panel>
          ))}
        </Tabs.Root>
      </CardContent>
    </Card>
  );
}
