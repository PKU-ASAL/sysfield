import { lazy, Suspense } from "react";
import { Skeleton } from "./ui/skeleton";

const Scores = lazy(() => import("../views/scoreboard"));
const Availability = lazy(() => import("../views/sla"));
interface DashboardProps {
  campaignId?: string;
  contestant?: boolean;
}

export function ScoreboardView(props: DashboardProps) {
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
