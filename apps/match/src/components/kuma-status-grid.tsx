import type { SlaCheck } from "../types";
import { cn } from "../lib/utils";

export function KumaStatusGrid({
  checks,
  label,
}: {
  checks: SlaCheck[];
  label: string;
}) {
  return (
    <div
      className="grid min-w-0 grid-flow-col auto-cols-fr gap-0.5"
      role="list"
      aria-label={`${label} 最近检查`}
    >
      {checks.length ? (
        checks
          .slice(-60)
          .map((check) => (
            <span
              key={check.timestamp}
              role="listitem"
              tabIndex={0}
              title={`${check.status === "up" ? "未检测到中断" : check.status === "down" ? "探测失败" : "暂无采样"} · ${new Date(check.timestamp * 1000).toLocaleString("zh-CN")}${check.response_ms == null ? "" : ` · ${Math.round(check.response_ms)} ms`}`}
              aria-label={`${label} ${new Date(check.timestamp * 1000).toLocaleString("zh-CN")}：${check.status}`}
              className={cn(
                "h-6 min-w-0 rounded-[3px] outline-none focus-visible:ring-2 focus-visible:ring-ring",
                check.status === "up"
                  ? "bg-ok"
                  : check.status === "down"
                    ? "bg-bad"
                    : "bg-muted",
              )}
            />
          ))
      ) : (
        <span className="col-span-full text-xs text-muted-foreground">
          暂无采样
        </span>
      )}
    </div>
  );
}
