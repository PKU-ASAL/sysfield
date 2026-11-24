import { useState, type Dispatch, type SetStateAction } from "react";
import { api } from "../../lib/api";
import { fmtTime } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import { ResourceState, Refresh } from "../../components/page";
import { Badge } from "../../components/ui/badge";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
} from "../../components/ui/card";
import type { ColumnDef } from "@tanstack/react-table";
import { CursorPagination, DataTable } from "../../components/data-table";
import type { FlagProgress, SubmissionHistory } from "../../types";

const labels: Record<string, string> = {
  correct: "正确",
  incorrect: "错误",
  already_solved: "已解答",
  denied: "已拒绝",
  closed: "比赛已关闭",
  locked: "环境未解锁",
};

type HistoryItem = Omit<SubmissionHistory["items"][number], "status"> & {
  status: string;
};
type AdminHistoryItem = HistoryItem & {
  team_name: string;
  assignment_id: string;
  scenario_name: string;
};

export function SubmissionHistoryTable({
  items,
  admin = false,
}: {
  items: (HistoryItem | AdminHistoryItem)[];
  admin?: boolean;
}) {
  const columns: ColumnDef<HistoryItem | AdminHistoryItem>[] = [
    {
      id: "submitted_at",
      header: "提交时间",
      cell: ({ row }) => fmtTime(row.original.submitted_at),
    },
    ...(admin
      ? ([
          {
            id: "team",
            header: "队伍",
            cell: ({ row }) => (row.original as AdminHistoryItem).team_name,
          },
          {
            id: "scenario",
            header: "赛题 / 环境",
            cell: ({ row }) =>
              `${(row.original as AdminHistoryItem).scenario_name} · ${(row.original as AdminHistoryItem).assignment_id}`,
          },
        ] as ColumnDef<HistoryItem | AdminHistoryItem>[])
      : []),
    {
      id: "generation",
      header: "环境代次",
      cell: ({ row }) =>
        row.original.generation === undefined
          ? "—"
          : `G${row.original.generation}`,
    },
    {
      id: "checkpoint",
      header: "计分点",
      cell: ({ row }) => row.original.checkpoint ?? "—",
    },
    {
      id: "status",
      header: "结果",
      cell: ({ row }) => labels[row.original.status],
    },
    {
      id: "score_delta",
      header: "新增积分",
      cell: ({ row }) => `+${row.original.score_delta}`,
    },
  ];
  return (
    <DataTable
      columns={columns}
      data={items}
      getRowId={(item) => item.id}
      pagination="none"
      label="Flag 提交历史"
      minTableWidth={560}
    />
  );
}

export function SubmissionHistoryPagination({
  history,
  cursors,
  setCursors,
  label = "提交历史分页",
}: {
  history: {
    refreshing: boolean;
    error?: Error;
    data?: { next_cursor?: string };
  };
  cursors: string[];
  setCursors: Dispatch<SetStateAction<string[]>>;
  label?: string;
}) {
  return (
    <CursorPagination
      label={label}
      page={cursors.length}
      busy={history.refreshing}
      hasNext={!history.error && !!history.data?.next_cursor}
      onPrevious={() => setCursors((current) => current.slice(0, -1))}
      onNext={() => {
        const next = history.data?.next_cursor;
        if (next) setCursors((current) => [...current, next]);
      }}
      onLatest={() => setCursors([""])}
    />
  );
}

export function SubmissionStatus({ assignmentId }: { assignmentId: string }) {
  const path = `/v1/contestant/assignments/${encodeURIComponent(assignmentId)}`;
  const progress = useResource(
    path + "/progress",
    () => api.get<FlagProgress>(path + "/progress"),
    15000,
  );
  const [cursors, setCursors] = useState<string[]>([""]);
  const cursor = cursors[cursors.length - 1];
  const history = useResource(
    `${path}/submissions:${cursor}`,
    () =>
      api.get<SubmissionHistory>(
        `${path}/submissions${cursor ? `?cursor=${encodeURIComponent(cursor)}` : ""}`,
      ),
    cursor ? 0 : 15000,
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle>提交状态</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <ResourceState resource={progress}>
          {progress.data && (
            <div className="flex flex-col gap-2">
              <p className="text-sm">
                已完成 {progress.data.solved} / {progress.data.items.length}{" "}
                个计分点 · {progress.data.score} 分
              </p>
              <div className="flex flex-wrap gap-2">
                {progress.data.items.map((item) => (
                  <Badge
                    key={item.number}
                    variant={item.solved ? "secondary" : "outline"}
                  >
                    计分点 {item.number} ·{" "}
                    {item.solved ? `已解答 ${item.score} 分` : "未解答"}
                  </Badge>
                ))}
              </div>
            </div>
          )}
        </ResourceState>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium">提交历史</h3>
          <Refresh resource={history} compact label="刷新提交历史" />
        </div>
        <ResourceState resource={history}>
          {history.data && (
            <>
              <p className="text-xs text-muted-foreground">
                完整提交记录始于 {fmtTime(history.data.complete_since)}
                ；此前仅恢复已有的正确或重复提交事件，记录可能不完整。
              </p>
              {history.data.items.length === 0 ? (
                <p className="py-3 text-sm text-muted-foreground">
                  暂无提交记录
                </p>
              ) : (
                <SubmissionHistoryTable items={history.data.items} />
              )}
              <SubmissionHistoryPagination
                history={history}
                cursors={cursors}
                setCursors={setCursors}
              />
            </>
          )}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
