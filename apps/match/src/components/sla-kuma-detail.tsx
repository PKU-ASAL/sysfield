import type { SlaEnvironment } from "../types";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { KumaStatusGrid } from "./kuma-status-grid";

export function SlaKumaDetail({
  environment,
  windowSeconds,
  title,
}: {
  environment: SlaEnvironment;
  windowSeconds: number;
  title?: string;
}) {
  return (
    <Card size="sm" className="gap-2">
      <CardHeader>
        <CardTitle>{title ?? environment.team_id ?? "环境服务"}</CardTitle>
        <CardDescription>
          {environment.topology} · 最近 {Math.round(windowSeconds / 3600)} 小时
        </CardDescription>
      </CardHeader>
      <CardContent>
        <div className="flex flex-col divide-y">
          {environment.services.map((service) => {
            const checks = service.checks ?? [];
            const last = checks[checks.length - 1];
            return (
              <div
                key={`${service.node}:${service.service}`}
                className="grid min-w-0 items-center gap-2 py-2 sm:grid-cols-[12rem_minmax(0,1fr)_9rem]"
              >
                <div className="flex min-w-0 items-center gap-2">
                  <Badge
                    variant={
                      last?.status === "up"
                        ? "ok"
                        : last?.status === "down"
                          ? "bad"
                          : "secondary"
                    }
                  >
                    {checks.length
                      ? `${(service.uptime * 100).toFixed(1)}%`
                      : "—"}
                  </Badge>
                  <div className="min-w-0">
                    <p className="truncate font-medium" title={service.service}>
                      {service.service}
                    </p>
                    <p className="truncate text-xs text-muted-foreground">
                      {service.node}
                    </p>
                  </div>
                </div>
                <KumaStatusGrid checks={checks} label={service.service} />
                <span className="text-xs tabular-nums text-muted-foreground sm:text-right">
                  {service.average_response_ms == null
                    ? "暂无响应时间"
                    : `${Math.round(service.average_response_ms)} ms 平均响应`}
                </span>
              </div>
            );
          })}
          {!environment.services.length && (
            <p className="text-sm text-muted-foreground">暂无服务检查</p>
          )}
        </div>
        <p className="mt-2 text-xs text-muted-foreground">
          绿色：正常 · 红色：中断 ·
          灰色：无采样。响应时间为成功探测的平均总耗时。
        </p>
      </CardContent>
    </Card>
  );
}
