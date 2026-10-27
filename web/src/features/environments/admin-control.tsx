import { useRef, useState } from "react";
import { adminApi } from "../../lib/api";
import { notify } from "../../lib/notify";
import { Failure } from "../../components/page";
import { Button } from "../../components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "../../components/ui/dialog";
import type { AssignmentSummary } from "../../types";

export type Operation = "pause" | "resume" | "archive";
export const controlLabels = {
  pause: "暂停环境",
  resume: "恢复环境",
  archive: "归档并回收环境",
};
export function environmentControlLabel(
  a: Pick<
    AssignmentSummary,
    "admin_archived" | "admin_paused" | "suspend_pending" | "cleanup_state"
  >,
) {
  if (a.admin_archived)
    return a.cleanup_state === "complete"
      ? "已归档 · 资源已回收"
      : "归档回收中";
  if (a.admin_paused) return a.suspend_pending ? "暂停回收中" : "管理员已暂停";
  return undefined;
}
export function AdminEnvironmentControl({
  assignment,
  label,
  operation,
  onClose,
  onChange,
}: {
  assignment: AssignmentSummary;
  label: string;
  operation: Operation;
  onClose: () => void;
  onChange: () => void;
}) {
  const [reason, setReason] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const request = useRef({
    key: crypto.randomUUID(),
    generation: assignment.generation ?? 0,
    version: assignment.control_version ?? 0,
  });
  return (
    <>
      <Dialog
        open={!!operation}
        onOpenChange={(v) => {
          if (!pending && !v) onClose();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {operation ? controlLabels[operation] : "环境操作"}？
            </DialogTitle>
            <DialogDescription>
              {label} · {assignment.assignment_id} · G
              {assignment.generation ?? 0}。<br />
              {operation === "pause"
                ? "撤销接入并释放运行资源，必须由管理员恢复，选手不能自行激活。不是内存快照，不保证容器内临时改动保留。"
                : operation === "resume"
                  ? "恢复后按原代次重新准备环境；不会自动暂停其他环境。原本失败的环境仍需管理员显式重置。"
                  : "归档当前队伍／对局的这一个赛题环境，撤销接入并回收当前及历史代次资源。保留成绩、事件和观测，不可重新激活。不是容器快照或自动 ZIP 导出。"}
              <br />
              红蓝对抗双方共享此环境时，操作对双方生效；其他环境不受影响。
            </DialogDescription>
          </DialogHeader>
          <label className="grid gap-2 text-sm">
            操作原因
            <textarea
              aria-label="操作原因"
              className="rounded-md border p-2"
              maxLength={2000}
              value={reason}
              disabled={pending}
              onChange={(e) => setReason(e.target.value)}
            />
          </label>
          {error && <Failure error={error} />}
          <DialogFooter>
            <Button
              variant="outline"
              disabled={pending}
              onClick={() => onClose()}
            >
              取消
            </Button>
            <Button
              variant="destructive"
              disabled={pending || !reason.trim()}
              onClick={async () => {
                if (!operation || !request.current) return;
                setPending(true);
                setError(undefined);
                try {
                  await adminApi.post(
                    `/v1/assignments/${encodeURIComponent(assignment.assignment_id)}/${operation}`,
                    {
                      reason,
                      expected_generation: request.current.generation,
                      expected_version: request.current.version,
                    },
                    { "Idempotency-Key": request.current.key },
                  );
                  notify(
                    `${controlLabels[operation]}已受理，请查看环境状态确认完成`,
                  );
                  onClose();
                  onChange();
                } catch (e) {
                  setError(e instanceof Error ? e : new Error(String(e)));
                } finally {
                  setPending(false);
                }
              }}
            >
              {pending ? "提交中…" : "确认操作"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
