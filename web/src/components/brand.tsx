import { cn } from "../lib/utils";

// 品牌标识：CyberField logo + 标题 + 副标题。管理端与选手端共用，保证风格一致。
export function Brand({ subtitle, className }: { subtitle: string; className?: string }) {
  return (
    <div className={cn("flex items-center gap-2", className)}>
      <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-primary text-primary-foreground">
        &#9876;
      </div>
      <div>
        <div className="text-sm font-semibold">CyberField</div>
        <div className="text-xs text-muted-foreground">{subtitle}</div>
      </div>
    </div>
  );
}
