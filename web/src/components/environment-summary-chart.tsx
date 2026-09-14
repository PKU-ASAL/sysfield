import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import type { AssignmentList, Phase } from "../types";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
  CardFooter,
} from "./ui/card";
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "./ui/chart";
import { LinkButton, Blank } from "./page";
import { campaignUrl } from "../features/campaigns/context";
import { PHASE } from "../lib/format";

const config = {
  count: { label: "环境数", color: "var(--chart-1)" },
} satisfies ChartConfig;

export function EnvironmentSummary({
  campaignId,
  data,
}: {
  campaignId: string;
  data: AssignmentList;
}) {
  const counts = new Map<Phase, number>();
  for (const assignment of data.assignments)
    counts.set(assignment.phase, (counts.get(assignment.phase) ?? 0) + 1);
  const rows = [...counts].map(([phase, count]) => ({
    phase: PHASE[phase]?.label ?? phase,
    count,
  }));
  return (
    <Card>
      <CardHeader>
        <CardTitle>环境阶段分布</CardTitle>
        <CardDescription>
          展示编排阶段；业务服务是否正常请查看服务状态。
        </CardDescription>
      </CardHeader>
      <CardContent>
        {rows.length ? (
          <ChartContainer
            config={config}
            className="h-52 w-full"
            aria-label="环境阶段分布"
          >
            <BarChart
              accessibilityLayer
              data={rows}
              margin={{ left: -20, right: 12, top: 8 }}
            >
              <CartesianGrid vertical={false} />
              <XAxis
                tick={{ fill: "var(--muted-foreground)" }}
                dataKey="phase"
                axisLine={false}
                tickLine={false}
              />
              <YAxis
                tick={{ fill: "var(--muted-foreground)" }}
                allowDecimals={false}
                axisLine={false}
                tickLine={false}
              />
              <ChartTooltip content={<ChartTooltipContent />} />
              <Bar
                dataKey="count"
                fill="var(--color-count)"
                radius={4}
                maxBarSize={48}
                isAnimationActive={false}
              />
            </BarChart>
          </ChartContainer>
        ) : (
          <Blank
            title="暂无环境"
            description="完成比赛筹备后，环境阶段会显示在这里。"
          />
        )}
      </CardContent>
      <CardFooter>
        <LinkButton
          variant="ghost"
          to={campaignUrl(campaignId, "environments")}
        >
          查看全部环境
        </LinkButton>
      </CardFooter>
    </Card>
  );
}
