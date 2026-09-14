import { cn } from "../lib/utils";

type Status = "up" | "down" | "unknown";

export function StatusDot({ status }: { status: Status }) {
  return (
    <span
      role="img"
      aria-label={
        status === "up" ? "正常" : status === "down" ? "异常" : "未知"
      }
      className={cn(
        "inline-block size-2 shrink-0 rounded-full",
        status === "up" && "bg-ok",
        status === "down" && "bg-bad",
        status === "unknown" && "bg-info",
      )}
    />
  );
}
