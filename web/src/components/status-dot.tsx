import { cn } from "../lib/utils";

type Status = "up" | "down" | "unknown";

export function StatusDot({ status }: { status: Status }) {
  return (
    <span
      className={cn(
        "inline-block h-2 w-2 shrink-0 rounded-full",
        status === "up" && "animate-sla-breathe bg-ok",
        status === "down" && "animate-sla-breathe bg-bad",
        status === "unknown" && "bg-info",
      )}
    />
  );
}
