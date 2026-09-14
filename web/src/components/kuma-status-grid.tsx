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
      className="grid min-w-0 grid-flow-col auto-cols-fr gap-1.5"
      role="list"
      aria-label={`${label} 最近检查`}
    >
      {checks.length ? (
        checks
          .slice(-30)
          .map((check) => (
            <span
              key={check.timestamp}
              role="listitem"
              tabIndex={0}
              title={`${check.status} · ${new Date(check.timestamp * 1000).toLocaleString("zh-CN")}`}
              aria-label={`${label} ${new Date(check.timestamp * 1000).toLocaleString("zh-CN")}：${check.status}`}
              className={cn(
                "h-5 min-w-0 rounded-[3px] outline-none focus-visible:ring-2 focus-visible:ring-ring",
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
