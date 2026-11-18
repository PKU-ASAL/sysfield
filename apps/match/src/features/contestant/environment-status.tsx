import type { AssignmentSummary } from "../../types";

// Why an environment finally failed, in the contestant's terms. The stored
// failure message is written for administrators and is not shown here.
const FAILURE: Record<string, string> = {
  timeout: "环境没有在期限内准备完成",
  rebuild_exhausted: "环境多次启动失败",
  assertion_failed: "环境启动后自检未通过",
  subnet_exhausted: "平台可用网段不足",
};

// What the contestant should expect of an environment that is not ready:
// wait, or act. A final failure is never described as updating by itself.
export function EnvironmentStatus({
  assignment,
}: {
  assignment: AssignmentSummary;
}) {
  if (!assignment.active || assignment.outcome === "ready") return null;
  if (assignment.outcome === "failed")
    return (
      <div role="region" aria-label="环境状态说明" className="text-sm">
        <p role="alert" className="text-destructive">
          {FAILURE[assignment.failure_class ?? ""] ?? "环境启动失败"}
          ，不会自动恢复。
        </p>
        <p className="mt-1 text-muted-foreground">
          请在本页下方申请重置；无法申请时联系管理员。
        </p>
      </div>
    );
  if (assignment.phase === "ready") return null;
  return (
    <div
      role="region"
      aria-label="环境状态说明"
      className="text-sm text-muted-foreground"
    >
      <p>
        {assignment.phase === "failed"
          ? "本次启动失败，平台正在自动重建，状态会自动更新。"
          : "环境尚未就绪，状态会自动更新。"}
      </p>
    </div>
  );
}
