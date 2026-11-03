import type { SlaEnvironment } from "../../types";

// 24 one-hour buckets cover the whole window, rather than only the last probes.
export function EnvironmentSlaBar({
  environment,
  end,
}: {
  environment?: SlaEnvironment;
  end: number;
}) {
  const services = environment?.services ?? [];
  const buckets = Array.from({ length: 24 }, (_, i) => {
    const start = end - (24 - i) * 3600;
    const checks = services.flatMap((s) =>
      (s.checks ?? []).filter(
        (c) => c.timestamp >= start && c.timestamp < start + 3600,
      ),
    );
    const status = checks.some((c) => c.status === "down")
      ? "down"
      : checks.length && checks.every((c) => c.status === "up")
        ? "up"
        : "unknown";
    return { start, status };
  });
  return (
    <div className="flex h-5 items-stretch gap-0.5" aria-label="近24小时 SLA">
      {buckets.map((b) => (
        <span
          key={b.start}
          tabIndex={0}
          title={`${new Date(b.start * 1000).toLocaleString("zh-CN")} · ${b.status === "up" ? "已采样服务正常" : b.status === "down" ? "检测到中断" : "无采样"}`}
          className={`min-w-0 flex-1 rounded-sm ${b.status === "up" ? "bg-ok" : b.status === "down" ? "bg-bad" : "bg-muted"}`}
        />
      ))}
    </div>
  );
}
