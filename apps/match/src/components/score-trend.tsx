import { useMemo } from "react";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";
import type { ScoreSeries } from "../types";
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "@/components/ui/chart";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";

const tickFormat = new Intl.DateTimeFormat("zh-CN", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});
const detailFormat = new Intl.DateTimeFormat("zh-CN", {
  month: "numeric",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

export function ScoreTrend({ series }: { series: ScoreSeries[] }) {
  const { data, config, lines } = useMemo(() => {
    const lines = series
      .filter((s) => s.points.length > 0)
      .map((s, index) => ({ ...s, key: `team${index}` }));
    const config: ChartConfig = {};
    const rows = new Map<number, Record<string, number>>();
    for (const [index, s] of lines.entries()) {
      config[s.key] = {
        label: lines.some(
          (other) => other.key !== s.key && other.name === s.name,
        )
          ? `${s.name} · ${s.campaign_id}`
          : s.name,
        color: `var(--chart-${(index % 5) + 1})`,
      };
      for (const point of s.points) {
        const row = rows.get(point.t) ?? { time: point.t };
        row[s.key] = point.score;
        rows.set(point.t, row);
      }
    }
    // Scores are cumulative: carry known values forward, never invent values before the first sample.
    const data = [...rows.values()].sort((a, b) => a.time - b.time);
    const last: Record<string, number> = {};
    for (const row of data) {
      for (const s of lines) {
        if (row[s.key] !== undefined) last[s.key] = row[s.key];
        else if (last[s.key] !== undefined) row[s.key] = last[s.key];
      }
    }
    return { data, config, lines };
  }, [series]);

  if (!data.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>暂无得分趋势</EmptyTitle>
          <EmptyDescription>
            首次得分记录产生后，将在这里展示变化。
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );

  return (
    <ChartContainer
      config={config}
      className="h-52 w-full min-w-0 sm:h-56"
      aria-label="得分随时间趋势"
    >
      <LineChart
        accessibilityLayer
        data={data}
        margin={{ top: 12, right: 16, left: 0, bottom: 4 }}
      >
        <CartesianGrid vertical={false} />
        <XAxis
          tick={{ fill: "var(--muted-foreground)" }}
          dataKey="time"
          type="number"
          domain={["dataMin", "dataMax"]}
          tickFormatter={(t) => tickFormat.format(new Date(t * 1000))}
          tickLine={false}
          axisLine={false}
          minTickGap={40}
        />
        <YAxis
          tick={{ fill: "var(--muted-foreground)" }}
          width={44}
          tickLine={false}
          axisLine={false}
        />
        <ChartTooltip
          content={
            <ChartTooltipContent
              labelFormatter={(_, payload) =>
                detailFormat.format(
                  new Date(Number(payload[0]?.payload.time) * 1000),
                )
              }
            />
          }
        />
        <ChartLegend content={<ChartLegendContent className="flex-wrap" />} />
        {lines.map((s, index) => (
          <Line
            key={s.key}
            dataKey={s.key}
            type="stepAfter"
            stroke={`var(--color-${s.key})`}
            strokeWidth={2}
            strokeDasharray={
              index < 5 ? undefined : `${4 + Math.floor(index / 5) * 2} 3`
            }
            dot={data.filter((row) => row[s.key] !== undefined).length === 1}
            activeDot={{ r: 4 }}
            isAnimationActive={false}
          />
        ))}
      </LineChart>
    </ChartContainer>
  );
}
