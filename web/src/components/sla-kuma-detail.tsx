import { CheckCircle2, CircleAlert, Info, RefreshCw } from "lucide-react";
import type { SlaEnvironment, SlaService } from "../types";
import { Badge } from "./ui/badge";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "./ui/card";
import { KumaStatusGrid } from "./kuma-status-grid";
import { cn } from "../lib/utils";

export interface SlaKumaDetailProps {
  environment: SlaEnvironment;
  windowSeconds: number;
}
type EnvironmentStatus = {
  label: string;
  description: string;
  variant: "ok" | "bad" | "secondary";
  icon: typeof CheckCircle2;
};

function statusFor(environment: SlaEnvironment): EnvironmentStatus {
  const latest = environment.services
    .map((s) => s.segments[s.segments.length - 1])
    .filter(Boolean);
  if (!latest.length)
    return {
      label: "无采样",
      description: "等待服务上报检查结果",
      variant: "secondary",
      icon: Info,
    };
  if (latest.some((s) => !s?.up))
    return {
      label: "部分异常",
      description: "有服务最近一次检查失败",
      variant: "bad",
      icon: CircleAlert,
    };
  return {
    label: "全部正常",
    description: "所有已采样服务均可达",
    variant: "ok",
    icon: CheckCircle2,
  };
}
function ServiceRow({ service }: { service: SlaService }) {
  const last = service.segments[service.segments.length - 1];
  return (
    <div className="grid min-w-0 gap-1.5 py-2 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_5rem] sm:items-center sm:gap-3">
      <div className="min-w-0">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium" title={service.service}>
            {service.service}
          </span>
          <Badge variant={last ? (last.up ? "ok" : "bad") : "secondary"}>
            {last ? (last.up ? "正常" : "异常") : "无采样"}
          </Badge>
        </div>
        {service.node && (
          <p className="truncate text-xs text-muted-foreground">
            {service.node}
          </p>
        )}
      </div>
      <KumaStatusGrid checks={service.checks ?? []} label={service.service} />
      <span className="text-sm font-medium tabular-nums sm:text-right">
        {last ? `${(service.uptime * 100).toFixed(1)}%` : "—"}
      </span>
    </div>
  );
}
export function SlaKumaDetail({
  environment,
  windowSeconds,
}: SlaKumaDetailProps) {
  const status = statusFor(environment);
  const StatusIcon = status.icon;
  const hours = Math.max(1, Math.round(windowSeconds / 3600));
  const sampled = environment.services.filter((s) => s.segments.length > 0);
  const uptime = sampled.length
    ? sampled.reduce((total, s) => total + s.uptime, 0) / sampled.length
    : null;
  return (
    <Card className="gap-0" size="sm">
      <CardHeader className="gap-4 border-b pb-4 sm:flex-row sm:items-center">
        <div className="flex min-w-0 items-center gap-3">
          <div
            className={cn(
              "flex size-10 shrink-0 items-center justify-center rounded-full",
              status.variant === "ok"
                ? "bg-ok/10 text-ok"
                : status.variant === "bad"
                  ? "bg-bad/10 text-bad"
                  : "bg-muted text-muted-foreground",
            )}
          >
            <StatusIcon aria-hidden="true" />
          </div>
          <div className="min-w-0">
            <CardTitle className="truncate text-base">
              {environment.team_id || "环境状态"}
            </CardTitle>
            <CardDescription className="flex flex-wrap items-center gap-1">
              <span className="truncate">
                {environment.topology || "未命名环境"}
              </span>
              <span aria-hidden="true">·</span>
              <span>最近 {hours} 小时</span>
            </CardDescription>
          </div>
        </div>
        <CardAction className="flex items-center gap-2 sm:ml-auto">
          <Badge variant={status.variant}>{status.label}</Badge>
          {uptime !== null && (
            <span className="text-sm font-semibold tabular-nums text-ok">
              {(uptime * 100).toFixed(2)}% 可用
            </span>
          )}
        </CardAction>
      </CardHeader>
      <CardContent className="pt-1">
        <div className="flex flex-col divide-y">
          {environment.services.length ? (
            environment.services.map((s) => (
              <ServiceRow key={`${s.node}:${s.service}`} service={s} />
            ))
          ) : (
            <p className="py-5 text-sm text-muted-foreground">暂无服务检查</p>
          )}
        </div>
      </CardContent>
      <CardFooter className="flex flex-wrap justify-between gap-x-4 gap-y-2 text-xs text-muted-foreground">
        <div
          className="flex flex-wrap items-center gap-3"
          aria-label="状态图例"
        >
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2 rounded-full bg-ok" />
            正常
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2 rounded-full bg-warn" />
            降级
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2 rounded-full bg-bad" />
            中断
          </span>
        </div>
        <span className="inline-flex items-center gap-1.5">
          <RefreshCw aria-hidden="true" />每 30 秒刷新
        </span>
        <span className="sr-only">{status.description}</span>
      </CardFooter>
    </Card>
  );
}
