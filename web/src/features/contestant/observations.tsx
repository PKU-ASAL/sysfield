import { Input } from "../../components/ui/input";
import { fmtTime } from "../../lib/format";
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

type LogRange = { start: number; end: number; event: string };
const day = 24 * 60 * 60 * 1000;
function timestampNS(value: string) {
  const millis = Date.parse(value);
  const fraction = value.match(/\.(\d+)(?:Z|[+-]\d\d:\d\d)$/)?.[1] ?? "";
  return (
    BigInt(millis) * 1000000n +
    BigInt(fraction.padEnd(9, "0").slice(3, 9) || "0")
  );
}
function endMillis(value: string) {
  return Number((timestampNS(value) + 999999n) / 1000000n);
}

function initialRange(generation: Generation): LogRange {
  const end = generation.ended_at ? endMillis(generation.ended_at) : Date.now();
  return {
    start: generation.ended_at
      ? Date.parse(generation.started_at)
      : Math.max(Date.parse(generation.started_at), end - day),
    end,
    event: "",
  };
}
function localTime(value: number) {
  const date = new Date(value);
  return new Date(value - date.getTimezoneOffset() * 60_000)
    .toISOString()
    .slice(0, 23);
}
async function readStream(
  id: string,
  generation: Generation,
  range: LogRange,
  start: number,
  cursor: string,
) {
  const query = new URLSearchParams({ event_type: range.event });
  if (cursor) query.set("cursor", cursor);
  else {
    const startNS = BigInt(Math.trunc(start)) * 1000000n;
    query.set(
      "start",
      String(
        startNS < timestampNS(generation.started_at)
          ? timestampNS(generation.started_at)
          : startNS,
      ),
    );
    const endNS =
      BigInt(Math.trunc(Math.min(start + day, range.end))) * 1000000n;
    const bound = generation.ended_at
      ? timestampNS(generation.ended_at)
      : endNS;
    query.set("end", String(endNS > bound ? bound : endNS));
    query.set("limit", "200");
  }
  const seen = new Set<string>(cursor ? [cursor] : []);
  for (let scanned = 0; scanned < 60; scanned++) {
    const result = await api.get<StreamPage>(
      `${observationPath(id, generation.generation, "stream")}&${query}`,
    );
    if (
      result.status !== "success" ||
      !Array.isArray(result.data?.result) ||
      typeof result.pagination?.has_more !== "boolean" ||
      (result.pagination.has_more &&
        (!result.pagination.next_cursor ||
          seen.has(result.pagination.next_cursor)))
    )
      throw new UserError("观测响应或分页游标无效");
    if (
      !result.pagination.has_more ||
      result.data.result.some((row) => row.values.length > 0) ||
      scanned === 59
    )
      return result;
    const next = result.pagination.next_cursor!;
    seen.add(next);
    query.delete("start");
    query.delete("end");
    query.delete("limit");
    query.set("cursor", next);
  }
  throw new UserError("日志扫描未完成");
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
  const directoryValid =
    !!directory.data && !directory.pending && !directory.error;
  const canExport = directoryValid && !!generation;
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
      <Button
        size="sm"
        variant="outline"
        className="self-start"
        disabled={directory.pending || exporting}
        onClick={directory.refresh}
      >
        <RefreshCw data-icon="inline-start" />
        刷新观测代次
      </Button>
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
                尚无可选择的观测代次。当前响应未提供记录，不能据此判断采集尚未开始、记录已清理或权限变化。请刷新；持续为空时联系管理员检查环境和观测状态。
              </p>
            )}
          </CardContent>
        </Card>
      </ResourceState>
      {directoryValid &&
        (directory.data?.generations.length ?? 0) > 0 &&
        !generation && (
          <p role="status" className="text-sm text-muted-foreground">
            所选代次已不在当前列表，请选择上方可用代次。
          </p>
        )}
      {!directory.error && generation && (
        <ObservationContent
          key={`${assignment.assignment_id}:${selected}`}
          assignmentId={assignment.assignment_id}
          generation={generation}
        />
      )}
      <Card>
        <CardHeader>
          <CardTitle>归档导出</CardTitle>
          <CardDescription>
            {canExport
              ? `导出 G${selected} 已提交的观测快照`
              : "读取代次列表并选择可用代次后才能导出；列表为空不代表存在可下载的空归档。"}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col items-start gap-3">
          <Button
            disabled={exporting || !canExport}
            onClick={async () => {
              if (!canExport) return;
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
            {exporting
              ? "正在导出…"
              : canExport
                ? `导出 G${selected}`
                : "暂无可导出的代次"}
          </Button>
          {exportError && <Failure error={exportError} />}
        </CardContent>
      </Card>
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
  const [range, setRange] = useState(() => initialRange(generation));
  const [startInput, setStartInput] = useState(() => localTime(range.start));
  const [endInput, setEndInput] = useState(() => localTime(range.end));
  const [event, setEvent] = useState("");
  const [rangeError, setRangeError] = useState<Error>();
  const [position, setPosition] = useState(() => ({
    start: range.start,
    cursor: "",
  }));
  const [history, setHistory] = useState<(typeof position)[]>([]);
  const stream = useResource(
    `observation-stream:${assignmentId}:${generation.generation}:${range.start}:${range.end}:${range.event}:${position.start}:${position.cursor}`,
    () =>
      readStream(
        assignmentId,
        generation,
        range,
        position.start,
        position.cursor,
      ),
  );
  function move(next: typeof position) {
    if (
      next.cursor &&
      history.some(
        (page) => page.start === next.start && page.cursor === next.cursor,
      )
    ) {
      setRangeError(new UserError("分页游标重复，请重新查询或使用归档导出。"));
      return;
    }
    setHistory((current) => [...current, position]);
    setPosition(next);
  }
  const segmentEnd = Math.min(position.start + day, range.end);
  const events =
    stream.data?.data.result.flatMap((entry) => entry.values) ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>观测事件</CardTitle>
        <CardDescription>
          G{generation.generation} ·
          在线日志查询；历史代次默认从开始时间查询，长区间按最多 24
          小时分段。每次最多跳过 60 个空页，较长空白区间可直接调整开始时间。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            const start = Date.parse(startInput),
              end = Date.parse(endInput);
            const bound = generation.ended_at
              ? endMillis(generation.ended_at)
              : Date.now();
            if (
              !Number.isFinite(start) ||
              !Number.isFinite(end) ||
              start < Math.max(0, Date.parse(generation.started_at)) ||
              end <= start ||
              end > bound
            ) {
              setRangeError(
                new UserError(
                  "请选择该代次起止时间内的有效范围，结束时间不能晚于当前时间。",
                ),
              );
              return;
            }
            setRangeError(undefined);
            setRange({ start, end, event });
            setPosition({ start, cursor: "" });
            setHistory([]);
            stream.refresh();
          }}
        >
          <label className="flex min-w-0 flex-col gap-1 text-sm">
            开始时间
            <Input
              type="datetime-local"
              step="0.001"
              value={startInput}
              onChange={(e) => setStartInput(e.target.value)}
            />
          </label>
          <label className="flex min-w-0 flex-col gap-1 text-sm">
            结束时间
            <Input
              type="datetime-local"
              step="0.001"
              value={endInput}
              onChange={(e) => setEndInput(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1 text-sm">
            事件类型
            <select
              className="rounded-md border bg-background p-2"
              value={event}
              onChange={(e) => setEvent(e.target.value)}
            >
              <option value="">全部事件</option>
              <option value="process_exec">进程执行</option>
              <option value="process_exit">进程退出</option>
              <option value="process_kprobe">内核探针</option>
            </select>
          </label>
          <Button type="submit" disabled={stream.pending}>
            查询日志
          </Button>
          {!generation.ended_at && (
            <Button
              type="button"
              variant="outline"
              onClick={() => setEndInput(localTime(Date.now()))}
            >
              结束时间设为现在
            </Button>
          )}
        </form>
        {rangeError && <Failure error={rangeError} />}
        <p className="text-xs text-muted-foreground">
          本次范围：{fmtTime(new Date(range.start).toISOString())} —{" "}
          {fmtTime(new Date(range.end).toISOString())}。当前时段：
          {fmtTime(new Date(position.start).toISOString())} —{" "}
          {fmtTime(new Date(segmentEnd).toISOString())}，第 {history.length + 1}{" "}
          页。
        </p>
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
              本页暂无观测事件。仍有后续页面或时段时请继续查询；在线结果不代表规范归档完整或采集正常。
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              disabled={stream.pending || history.length === 0}
              onClick={() => {
                setPosition(history[history.length - 1]);
                setHistory((current) => current.slice(0, -1));
              }}
            >
              上一页日志
            </Button>
            {stream.data?.pagination.has_more ? (
              <Button
                disabled={stream.pending || !!stream.error}
                onClick={() =>
                  move({
                    start: position.start,
                    cursor: stream.data!.pagination.next_cursor!,
                  })
                }
              >
                下一页日志
              </Button>
            ) : segmentEnd < range.end ? (
              <Button
                disabled={stream.pending || !!stream.error}
                onClick={() => move({ start: segmentEnd, cursor: "" })}
              >
                下一个时段
              </Button>
            ) : (
              <span className="text-sm text-muted-foreground">
                所选范围的在线查询已结束；完整证据请使用归档导出。
              </span>
            )}
          </div>
        </ResourceState>
      </CardContent>
    </Card>
  );
}
