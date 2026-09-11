import { cn } from "../lib/utils";
import type { SlaSegment } from "../lib/types";

export function UptimeBar({ segments }: { segments: SlaSegment[] }) {
  if (segments.length === 0) {
    return <div className="h-3.5 w-full rounded-full bg-muted" title="无数据" />;
  }
  return (
    <div className="flex h-3.5 w-full gap-px overflow-hidden rounded-full bg-muted">
      {segments.map((seg, i) => (
        <div
          key={i}
          className={cn("h-full", seg.up ? "bg-ok" : "bg-bad")}
          style={{ flexGrow: seg.duration_seconds }}
          title={`${seg.up ? "可达" : "不可达"} ${Math.round(seg.duration_seconds)}s`}
        />
      ))}
    </div>
  );
}
