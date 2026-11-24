import { lazy, Suspense } from "react";
import { Skeleton } from "@/components/ui/skeleton";

const Scores = lazy(() => import("../features/dashboards/scoreboard"));
const Availability = lazy(() => import("../features/dashboards/sla"));
interface DashboardProps {
  campaignId?: string;
  contestant?: boolean;
}

export function ScoreboardView(
  props: DashboardProps & { interactive?: boolean },
) {
  return (
    <Suspense
      fallback={<Skeleton className="h-80 w-full" aria-label="加载榜单" />}
    >
      <Scores {...props} />
    </Suspense>
  );
}
export function SlaView(props: DashboardProps) {
  return (
    <Suspense
      fallback={<Skeleton className="h-80 w-full" aria-label="加载服务状态" />}
    >
      <Availability {...props} />
    </Suspense>
  );
}
