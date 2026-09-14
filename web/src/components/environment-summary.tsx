import { lazy, Suspense } from "react";
import type { AssignmentList } from "../types";
import { Skeleton } from "./ui/skeleton";

const Chart = lazy(() =>
  import("./environment-summary-chart").then((module) => ({
    default: module.EnvironmentSummary,
  })),
);

export function EnvironmentSummary(props: {
  campaignId: string;
  data: AssignmentList;
}) {
  return (
    <Suspense
      fallback={<Skeleton className="h-80 w-full" aria-label="加载环境图表" />}
    >
      <Chart {...props} />
    </Suspense>
  );
}
