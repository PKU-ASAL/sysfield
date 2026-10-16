import { UserError } from "../../lib/errors";
import { useEffect, useState } from "react";
import { Download, RefreshCw } from "lucide-react";
import { Navigate, useParams } from "react-router-dom";
import { api } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import {
  Page,
  ResourceState,
  LinkButton,
  Failure,
  Blank,
} from "../../components/page";
import { Button } from "../../components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Badge } from "../../components/ui/badge";
import type { AssignmentSummary, ContestantMe } from "../../types";
import type { CampaignDetail } from "../../types";
import { ResetRequests } from "../environments/reset-requests";

type Generation = {
  generation: number;
  started_at: string;
  ended_at?: string;
  released: boolean;
};
type StreamPage = {
  status: "success";
  data: { result: { values: [string, string][] }[] };
  pagination: { has_more: boolean; next_cursor?: string };
};
type Checkpoint = {
  type: "checkpoint";
  count: number;
  complete: boolean;
  next_cursor?: string;
  snapshot: unknown;
};

function observationPath(
  id: string,
  generation: number,
  suffix: "stream" | "export",
) {
  return `/v1/assignments/${encodeURIComponent(id)}/observations/${suffix}?generation=${generation}`;
}

async function readStream(id: string, generation: Generation) {
  const end = generation.ended_at
    ? Date.parse(generation.ended_at)
    : Date.now();
  const start = Math.max(Date.parse(generation.started_at), end - 60 * 1000);
  const query = new URLSearchParams({
    start: String(start * 1e6),
    end: String(end * 1e6),
    limit: "200",
  });
  const path = `${observationPath(id, generation.generation, "stream")}&${query}`;
  const result = await api.get<StreamPage>(path);
  if (result.status !== "success" || !Array.isArray(result.data?.result)) {
    throw new UserError("观测响应无效");
  }
  return result;
}

async function downloadArchive(id: string, generation: number) {
  const chunks: string[] = [];
  let totalBytes = 0;
  let cursor = "";
  let snapshot = "";
  const seen = new Set<string>();
  for (let index = 0; index < 100; index++) {
    const path =
      observationPath(id, generation, "export") +
      (cursor ? `&cursor=${encodeURIComponent(cursor)}` : "");
    const response = await api.getRaw(path);
    if (!response.headers.get("content-type")?.includes("application/x-ndjson"))
      throw new UserError("归档响应格式无效");
    const body = await response.text();
    if (!body.endsWith("\n")) throw new UserError("归档下载中断");
    const lines = body.slice(0, -1).split("\n");
    let checkpoint: Checkpoint | undefined;
    let checkpointLine = "";
    let count = 0;
    for (const [position, line] of lines.entries()) {
      const frame: unknown = JSON.parse(line);
      if (!frame || typeof frame !== "object" || !("type" in frame))
        throw new UserError("归档记录无效");
      if (frame.type === "checkpoint" && position === lines.length - 1) {
        checkpoint = frame as Checkpoint;
        checkpointLine = line;
      } else if (frame.type === "event" && !checkpoint) {
        chunks.push(line);
        totalBytes += line.length + 1;
        if (totalBytes > 64 * 1024 * 1024)
          throw new UserError("归档超过浏览器下载上限，请使用命令行导出");
        count++;
      } else {
        throw new UserError("归档下载不完整");
      }
    }
    if (
      !checkpoint ||
      checkpoint.count !== count ||
      typeof checkpoint.complete !== "boolean"
    )
      throw new UserError("归档数据校验失败");
    const digest = JSON.stringify(checkpoint.snapshot);
    if (snapshot && snapshot !== digest) throw new UserError("归档快照已变化");
    snapshot = digest;
    chunks.push(checkpointLine);
    if (checkpoint.complete) {
      const url = URL.createObjectURL(
        new Blob([chunks.join("\n") + "\n"], { type: "application/x-ndjson" }),
      );
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `cyberfield-${id}-g${generation}.ndjson`;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      return;
    }
    if (!checkpoint.next_cursor || seen.has(checkpoint.next_cursor))
      throw new UserError("归档续传失败");
    seen.add(checkpoint.next_cursor);
    cursor = checkpoint.next_cursor;
  }
  throw new UserError("归档超过导出上限");
}

export function BlueObservationRoute({ me }: { me: ContestantMe }) {
  const { assignmentId = "" } = useParams();
  const assignment = me.assignments.find(
    (row) => row.assignment_id === assignmentId && !row.retired,
  );
  if (assignment?.seat_role === "red") {
    return (
      <Navigate
        replace
        to={`/campaigns/${encodeURIComponent(me.campaign_id)}/challenges/${encodeURIComponent(assignmentId)}`}
      />
    );
  }
  if (assignment?.seat_role !== "blue") {
    return (
      <Blank
        title="没有观测席位"
        description="当前身份不能读取这个对局的观测。"
      />
    );
  }
  return (
    <BlueObservationPage
      key={assignmentId}
      assignment={assignment}
      campaignId={me.campaign_id}
    />
  );
}

function BlueObservationPage({
  assignment,
  campaignId,
}: {
  assignment: AssignmentSummary;
  campaignId: string;
}) {
  const [selected, setSelected] = useState(assignment.generation ?? 0);
  useEffect(
    () => setSelected(assignment.generation ?? 0),
    [assignment.generation],
  );
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<Error>();
  const campaign = useResource(`contestant-campaign:${campaignId}`, () =>
    api.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(campaignId)}`),
  );
  const directory = useResource(
    `generations:${assignment.assignment_id}`,
    () =>
      api.get<{ generations: Generation[] }>(
        `/v1/assignments/${encodeURIComponent(assignment.assignment_id)}/observations/generations`,
      ),
    30000,
  );
  const generation = directory.data?.generations.find(
    (entry) => entry.generation === selected,
  );
  return (
    <Page
      title="观测工作区"
      description={`蓝队席位 · ${assignment.scenario_revision_id}`}
      actions={
        <LinkButton
          variant="outline"
          to={`/campaigns/${encodeURIComponent(campaignId)}/challenges`}
        >
          返回我的对局
        </LinkButton>
      }
    >
      <ResourceState resource={directory}>
        <Card>
          <CardHeader>
            <CardTitle>Generation</CardTitle>
            <CardDescription>选择当前或历史环境的观测范围</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            {directory.data?.generations.map((entry) => (
              <Button
                key={entry.generation}
                variant={entry.generation === selected ? "default" : "outline"}
                disabled={exporting}
                onClick={() => setSelected(entry.generation)}
              >
                G{entry.generation}
                {entry.ended_at ? " · 历史" : " · 当前"}
              </Button>
            ))}
            {directory.data?.generations.length === 0 && (
              <p className="text-sm text-muted-foreground">
                暂无 generation 记录
              </p>
            )}
          </CardContent>
        </Card>
      </ResourceState>
      {generation && (
        <ObservationContent
          key={`${assignment.assignment_id}:${selected}`}
          assignmentId={assignment.assignment_id}
          generation={generation}
        />
      )}
      {generation && (
        <Card>
          <CardHeader>
            <CardTitle>归档导出</CardTitle>
            <CardDescription>导出 G{selected} 已提交的观测快照</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col items-start gap-3">
            <Button
              disabled={exporting}
              onClick={async () => {
                setExporting(true);
                setExportError(undefined);
                try {
                  await downloadArchive(assignment.assignment_id, selected);
                } catch (error) {
                  setExportError(
                    error instanceof Error ? error : new Error(String(error)),
                  );
                } finally {
                  setExporting(false);
                }
              }}
            >
              <Download data-icon="inline-start" />
              {exporting ? "正在导出…" : `导出 G${selected}`}
            </Button>
            {exportError && <Failure error={exportError} />}
          </CardContent>
        </Card>
      )}
      {campaign.error && (
        <Failure error={campaign.error} retry={campaign.refresh} />
      )}
      {campaign.data?.mode === "adversarial" &&
        campaign.data.reset_max > 0 &&
        assignment.active && (
          <ResetRequests
            key={`reset:${assignment.assignment_id}`}
            assignmentId={assignment.assignment_id}
            canApprove={false}
          />
        )}
    </Page>
  );
}

function ObservationContent({
  assignmentId,
  generation,
}: {
  assignmentId: string;
  generation: Generation;
}) {
  const stream = useResource(
    `observation-stream:${assignmentId}:${generation.generation}`,
    () => readStream(assignmentId, generation),
    generation.ended_at ? 0 : 15000,
  );
  const events =
    stream.data?.data.result.flatMap((entry) => entry.values) ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>观测事件</CardTitle>
        <CardDescription>G{generation.generation} · 最近一分钟</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <Button
          size="sm"
          variant="outline"
          className="self-start"
          disabled={stream.pending}
          onClick={stream.refresh}
        >
          <RefreshCw data-icon="inline-start" />
          刷新
        </Button>
        <ResourceState resource={stream}>
          {events.length ? (
            <div className="max-h-[36rem] divide-y overflow-y-auto border-y">
              {events.map(([time, raw], index) => {
                let event: Record<string, unknown> = {};
                try {
                  event = JSON.parse(raw);
                } catch {
                  /* Keep malformed rows visible without trusting their shape. */
                }
                const kind =
                  ["process_exec", "process_exit", "process_kprobe"].find(
                    (name) => name in event,
                  ) ?? "event";
                const payload = event[kind];
                const subject =
                  payload && typeof payload === "object"
                    ? (payload as Record<string, unknown>)
                    : {};
                const process =
                  subject.process && typeof subject.process === "object"
                    ? (subject.process as Record<string, unknown>)
                    : {};
                const summary =
                  [subject.function_name, process.binary]
                    .filter(
                      (part): part is string =>
                        typeof part === "string" && part.length > 0,
                    )
                    .join(" · ") || "事件详情";
                return (
                  <div
                    key={`${time}:${index}`}
                    className="flex min-w-0 items-start gap-4 py-3 text-sm"
                  >
                    <span className="w-24 shrink-0 text-muted-foreground">
                      {new Date(Number(time) / 1e6).toLocaleTimeString("zh-CN")}
                    </span>
                    <Badge variant="secondary">{kind}</Badge>
                    <details className="min-w-0 flex-1">
                      <summary className="cursor-pointer break-all text-sm">
                        {summary}
                      </summary>
                      <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-3 font-mono text-xs">
                        {raw}
                      </pre>
                    </details>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              该时间段暂无观测事件
            </p>
          )}
          {stream.data?.pagination.has_more && (
            <p className="text-xs text-muted-foreground">
              当前仅显示第一页，请使用归档导出获取完整记录。
            </p>
          )}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
