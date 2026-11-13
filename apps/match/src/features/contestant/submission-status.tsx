import { useState, type Dispatch, type SetStateAction } from "react";
import { api } from "../../lib/api";
import { fmtTime } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import { ResourceState, Refresh } from "../../components/page";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
} from "../../components/ui/card";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "../../components/ui/table";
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
  return (
    <Table aria-label="Flag 提交历史">
      <TableHeader>
        <TableRow>
          <TableHead>提交时间</TableHead>
          {admin && <TableHead>队伍</TableHead>}
          {admin && <TableHead>赛题 / 环境</TableHead>}
          <TableHead>环境代次</TableHead>
          <TableHead>计分点</TableHead>
          <TableHead>结果</TableHead>
          <TableHead>新增积分</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow key={item.id}>
            <TableCell>{fmtTime(item.submitted_at)}</TableCell>
            {admin && (
              <TableCell>{(item as AdminHistoryItem).team_name}</TableCell>
            )}
            {admin && (
              <TableCell>
                {(item as AdminHistoryItem).scenario_name} ·{" "}
                {(item as AdminHistoryItem).assignment_id}
              </TableCell>
            )}
            <TableCell>
              {item.generation === undefined ? "—" : `G${item.generation}`}
            </TableCell>
            <TableCell>{item.checkpoint ?? "—"}</TableCell>
            <TableCell>{labels[item.status]}</TableCell>
            <TableCell>+{item.score_delta}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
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
    <nav aria-label={label} className="flex flex-wrap items-center gap-2">
      <Button
        variant="outline"
        disabled={history.refreshing || cursors.length === 1}
        onClick={() => setCursors((current) => current.slice(0, -1))}
      >
        上一页
      </Button>
      <span className="text-sm">第 {cursors.length} 页</span>
      <Button
        variant="outline"
        disabled={
          history.refreshing || !!history.error || !history.data?.next_cursor
        }
        onClick={() => {
          const next = history.data?.next_cursor;
          if (next) setCursors((current) => [...current, next]);
        }}
      >
        下一页
      </Button>
      {cursors.length > 1 && (
        <Button
          variant="ghost"
          disabled={history.refreshing}
          onClick={() => setCursors([""])}
        >
          返回最新
        </Button>
      )}
    </nav>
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
