import { useState } from "react";
import { adminApi } from "../../lib/api";
import { fmtTime } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import { Blank, Refresh, ResourceState } from "../../components/page";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "../../components/ui/card";
import type { AdminSubmissionHistory } from "../../types";
import {
  SubmissionHistoryPagination,
  SubmissionHistoryTable,
} from "../contestant/submission-status";

export function AdminSubmissionHistory({ campaignId }: { campaignId: string }) {
  const [cursors, setCursors] = useState<string[]>([""]);
  const cursor = cursors[cursors.length - 1];
  const history = useResource(
    `admin-submissions:${campaignId}:${cursor}`,
    () =>
      adminApi.get<AdminSubmissionHistory>(
        `/v1/campaigns/${encodeURIComponent(campaignId)}/submissions${cursor ? `?cursor=${encodeURIComponent(cursor)}` : ""}`,
      ),
    cursor ? 0 : 15000,
  );
  return (
    <Card>
      <CardHeader className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle>选手提交历史</CardTitle>
          <CardDescription>
            展示本场比赛所有队伍的 Agent 提交判定。
          </CardDescription>
        </div>
        <Refresh resource={history} compact label="刷新提交历史" />
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <ResourceState resource={history}>
          {history.data && (
            <>
              {history.data.items.length === 0 ? (
                <Blank title="暂无提交记录" />
              ) : (
                <SubmissionHistoryTable items={history.data.items} admin />
              )}
              <SubmissionHistoryPagination
                history={history}
                cursors={cursors}
                setCursors={setCursors}
                label="选手提交历史分页"
              />
            </>
          )}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
