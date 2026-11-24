import { useMemo } from "react";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";
import type { ScoreSeries } from "../types";
import {
  ChartContainer,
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
const datedTickFormat = new Intl.DateTimeFormat("zh-CN", {
  month: "long",
  day: "numeric",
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

export function ScoreTrend({
  series,
  selectedTeam,
}: {
  series: ScoreSeries[];
  selectedTeam?: string;
}) {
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
          ? `${s.name} · ${s.campaign_id}/${s.team_id}`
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

  const spansDays =
    new Date(data[0].time * 1000).toDateString() !==
    new Date(data[data.length - 1].time * 1000).toDateString();
  const formatter = spansDays ? datedTickFormat : tickFormat;
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <ChartContainer
        config={config}
        className="aspect-auto h-chart w-full min-w-0"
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
            tickFormatter={(time) => formatter.format(new Date(time * 1000))}
            tickLine={false}
            axisLine={false}
            minTickGap={spansDays ? 60 : 40}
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
          {lines.map((s, index) => (
            <Line
              key={s.key}
              dataKey={s.key}
              type="stepAfter"
              stroke={`var(--color-${s.key})`}
              strokeWidth={selectedTeam === s.team_id ? 4 : 2}
              strokeOpacity={
                selectedTeam && selectedTeam !== s.team_id ? 0.25 : 1
              }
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
      {/* 图例放在绘图区之外：队伍多、图例换行时不会挤压曲线。 */}
      <ul
        aria-label="图例"
        className="flex max-h-24 flex-wrap justify-center gap-x-4 gap-y-1.5 overflow-y-auto text-xs"
      >
        {lines.map((s, index) => (
          <li
            key={s.key}
            className={
              selectedTeam && selectedTeam !== s.team_id
                ? "flex items-center gap-1.5 opacity-40"
                : "flex items-center gap-1.5"
            }
          >
            <span
              aria-hidden="true"
              className="size-2 shrink-0 rounded-[2px]"
              style={{ background: `var(--chart-${(index % 5) + 1})` }}
            />
            {String(config[s.key]?.label ?? s.name)}
          </li>
        ))}
      </ul>
    </div>
  );
}
