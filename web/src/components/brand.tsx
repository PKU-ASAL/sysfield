import { Swords } from "lucide-react";
import { cn } from "../lib/utils";

// 品牌标识：CyberField logo + 标题 + 副标题。管理端与选手端共用，保证风格一致。
export function Brand({
  subtitle,
  className,
}: {
  subtitle: string;
  className?: string;
}) {
  return (
    <div className={cn("flex items-center gap-2.5", className)}>
      <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-linear-to-br from-primary to-chart-5 text-primary-foreground shadow-sm ring-1 ring-foreground/10">
        <Swords className="size-4" />
      </div>
      <div className="min-w-0">
        <div className="truncate text-sm font-semibold tracking-tight">
          CyberField
        </div>
        <div className="truncate text-xs text-muted-foreground">{subtitle}</div>
      </div>
    </div>
  );
}
