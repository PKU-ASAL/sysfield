import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import type { AssignmentRuntime, RuntimeDiagnosis } from "../../types";

// What each diagnosis means to the administrator reading it, and whether it
// asks for action. The wording follows the operations guide.
const DIAGNOSIS: Record<
  RuntimeDiagnosis,
  {
    label: string;
    variant: "secondary" | "info" | "warn" | "bad" | "ok";
    hint: string;
  }
> = {
  not_started: {
    label: "未开始",
    variant: "secondary",
    hint: "尚未向 worker 发出请求",
  },
  in_progress: { label: "进行中", variant: "info", hint: "控制器仍在推进" },
  waiting_for_worker: {
    label: "等待 worker",
    variant: "warn",
    hint: "没有可接收环境的 worker，或已选 worker 拒绝接纳（资源已满）；检查 worker 清单、可达性与剩余容量",
  },
  awaiting_cleanup: {
    label: "等待清理",
    variant: "warn",
    hint: "创建失败，拓扑保留到重建、重置或归档接手清理",
  },
  retrying_cleanup: {
    label: "清理重试中",
    variant: "warn",
    hint: "释放在 worker 上失败，控制器按退避间隔重新提交",
  },
  needs_recovery: {
    label: "需要处理",
    variant: "bad",
    hint: "同一释放已多次失败，控制器仍在重试",
  },
  settled: { label: "已结清", variant: "ok", hint: "" },
};

const INTENT: Record<string, string> = {
  apply: "创建",
  rebuild: "重建清理",
  suspend: "暂停",
  destroy: "销毁",
  archive: "归档",
};

const RESET_STATUS: Record<
  string,
  { label: string; variant: "secondary" | "info" | "warn" | "bad" | "ok" }
> = {
  awaiting_approval: { label: "等待审批", variant: "warn" },
  pending: { label: "等待执行", variant: "info" },
  running: { label: "清理旧代", variant: "info" },
  rebuilding: { label: "启动新代", variant: "info" },
  succeeded: { label: "已完成", variant: "ok" },
  failed: { label: "失败", variant: "bad" },
  rejected: { label: "已拒绝", variant: "secondary" },
  abandoned: { label: "已放弃等待（旧代隔离）", variant: "warn" },
};

// Where the environment lives in the runtime layer: one row per generation
// with the topology name the worker knows it by, the worker, and the newest
// journal row. A reset or cleanup that does not advance is explained by the
// oldest generation that is not settled.
export default function EnvironmentRuntime({
  assignmentId,
}: {
  assignmentId: string;
}) {
  const resource = useResource(
    `assignment-runtime:${assignmentId}`,
    async () => {
      const runtime = await adminApi.get<AssignmentRuntime>(
        `/v1/assignments/${encodeURIComponent(assignmentId)}/runtime`,
      );
      if (
        !runtime ||
        runtime.assignment_id !== assignmentId ||
        !Array.isArray(runtime.generations)
      )
        throw new Error("invalid runtime view");
      return runtime;
    },
    15000,
  );
  const generations = resource.data?.generations ?? [];
  const attention = generations.filter((g) => g.diagnosis === "needs_recovery");
  const reset = resource.data?.reset;
  const resetStatus = reset ? RESET_STATUS[reset.status] : undefined;
  return (
    <Card role="region" aria-label="运行位置">
      <CardHeader>
        <CardTitle>运行位置</CardTitle>
        <CardDescription>
          每一代环境的拓扑、所在 worker
          与最近一次运行操作。重置或清理不推进时，看最旧的未结清的一代。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {attention.map((g) => (
          <Alert key={g.generation} variant="destructive">
            <AlertTitle>第 {g.generation} 代需要处理</AlertTitle>
            <AlertDescription>
              到 worker {g.worker ?? "（未放置）"} 上按拓扑名 {g.topology}
              {g.operation?.run_id ? ` 和 Run ${g.operation.run_id}` : ""}{" "}
              排查。在该 worker
              上把拓扑销毁之后，控制器会在下一轮发现并继续，不需要修改数据库。
            </AlertDescription>
          </Alert>
        ))}
        {reset && (
          <div className="rounded-md border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">最近重置</span>
              <Badge variant={resetStatus?.variant ?? "secondary"}>
                {resetStatus?.label ?? reset.status}
              </Badge>
              <span className="text-muted-foreground">
                第 {reset.old_generation} 代
                {reset.new_generation !== undefined
                  ? ` → 第 ${reset.new_generation} 代`
                  : ""}
              </span>
            </div>
            {reset.failure && (
              <p role="alert" className="mt-2 text-destructive">
                {reset.failure}
              </p>
            )}
            {(reset.status === "running" || reset.status === "rebuilding") && (
              <p className="mt-2 text-muted-foreground">
                旧代清理完成后才会切换 generation。清理失败时到对应 worker
                按拓扑销毁，控制器下一轮会继续。
              </p>
            )}
            {reset.status === "abandoned" && (
              <p className="mt-2 text-muted-foreground">
                已停止等待重置；旧代仍隔离并继续清理，其他题可以继续。清理完成前不会复用旧地址或
                flag。
              </p>
            )}
          </div>
        )}
        {resource.error ? (
          <p role="alert" className="text-destructive">
            运行日志暂不可用，请稍后重试。
          </p>
        ) : !resource.data ? (
          <p className="text-muted-foreground">正在读取运行日志…</p>
        ) : generations.length ? (
          <div
            className="overflow-x-auto"
            tabIndex={0}
            role="region"
            aria-label="运行位置表格"
          >
            <table className="min-w-[48rem] w-full text-left text-sm">
              <thead>
                <tr>
                  {["代", "拓扑", "worker", "最近操作", "诊断"].map((label) => (
                    <th key={label} className="whitespace-nowrap p-2">
                      {label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {generations.map((g) => {
                  const diagnosis = DIAGNOSIS[g.diagnosis];
                  const op = g.operation;
                  return (
                    <tr key={g.generation} className="border-t align-top">
                      <td className="whitespace-nowrap p-2">
                        第 {g.generation} 代
                      </td>
                      <td className="p-2 font-mono text-xs">{g.topology}</td>
                      <td className="whitespace-nowrap p-2">
                        {g.worker ?? "未放置"}
                      </td>
                      <td className="p-2">
                        {op ? (
                          <div className="flex flex-col gap-1">
                            <span>
                              {INTENT[op.intent] ?? op.intent} ·{" "}
                              <span className="font-mono text-xs">
                                {op.status}
                              </span>
                              {op.retries > 0 && ` · 已重试 ${op.retries} 次`}
                            </span>
                            {op.run_id && (
                              <span className="font-mono text-xs text-muted-foreground">
                                {op.run_id}
                              </span>
                            )}
                            {op.error_code && (
                              <span className="font-mono text-xs text-destructive">
                                {op.error_code}
                              </span>
                            )}
                          </div>
                        ) : (
                          <span className="text-muted-foreground">
                            无运行记录
                          </span>
                        )}
                      </td>
                      <td className="p-2">
                        <div className="flex flex-col items-start gap-1">
                          <Badge variant={diagnosis?.variant ?? "secondary"}>
                            {diagnosis?.label ?? g.diagnosis}
                          </Badge>
                          {diagnosis?.hint && (
                            <span className="text-xs text-muted-foreground">
                              {diagnosis.hint}
                            </span>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="text-muted-foreground">环境尚未产生运行记录。</p>
        )}
      </CardContent>
    </Card>
  );
}
