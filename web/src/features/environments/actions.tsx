import {
  AdminEnvironmentControl,
  controlLabels,
  type Operation,
} from "./admin-control";
import type { AssignmentSummary, CampaignDetail } from "../../types";
import { useState, useRef } from "react";
import { Link } from "react-router-dom";
import { MoreHorizontal, RotateCcw, Eye } from "lucide-react";
import { adminApi } from "../../lib/api";
import { notify } from "../../lib/notify";
import { Failure } from "../../components/page";
import { Button } from "../../components/ui/button";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
} from "../../components/ui/dropdown-menu";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "../../components/ui/dialog";

export function EnvironmentActions({
  id,
  label,
  onReset,
  canReset = true,
  retired = false,
  assignment,
  campaignState,
}: {
  id: string;
  label: string;
  onReset: () => void;
  canReset?: boolean;
  retired?: boolean;
  assignment?: AssignmentSummary;
  campaignState?: CampaignDetail["state"];
}) {
  const [control, setControl] = useState<Operation>();
  const controlAvailable =
    assignment &&
    !retired &&
    campaignState &&
    ["committed", "open", "closed"].includes(campaignState);
  const resetKey = useRef<string>();
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={<Button variant="ghost" size="icon" />}
          aria-label={`${label}的更多操作`}
        >
          <MoreHorizontal />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuItem render={<Link to={encodeURIComponent(id)} />}>
              <Eye />
              查看详情
            </DropdownMenuItem>
            {controlAvailable && (
              <>
                <DropdownMenuItem
                  disabled={
                    !assignment.control_version ||
                    (assignment.admin_paused &&
                      (assignment.suspend_pending || campaignState !== "open"))
                  }
                  onClick={() =>
                    setControl(assignment.admin_paused ? "resume" : "pause")
                  }
                >
                  {assignment.admin_paused
                    ? controlLabels.resume
                    : controlLabels.pause}
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={!assignment.control_version}
                  onClick={() => setControl("archive")}
                >
                  {controlLabels.archive}
                </DropdownMenuItem>
              </>
            )}
            {!retired && !assignment?.admin_paused && (
              <DropdownMenuItem
                disabled={!canReset}
                onClick={() => {
                  resetKey.current = crypto.randomUUID();
                  setError(undefined);
                  setOpen(true);
                }}
              >
                <RotateCcw />
                {canReset ? "重置环境" : "开赛后可重置"}
              </DropdownMenuItem>
            )}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      {control && assignment && (
        <AdminEnvironmentControl
          key={control}
          assignment={assignment}
          label={label}
          operation={control}
          onClose={() => setControl(undefined)}
          onChange={onReset}
        />
      )}
      <Dialog
        open={open && !retired && !assignment?.admin_paused}
        onOpenChange={(v) => !pending && setOpen(v)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>重置环境？</DialogTitle>
            <DialogDescription>
              将重置 {label}
              ，推进环境代次并撤销现有接入。其他队伍的环境不受影响。
            </DialogDescription>
          </DialogHeader>
          {error && <Failure error={error} />}
          <DialogFooter>
            <Button
              variant="outline"
              disabled={pending}
              onClick={() => setOpen(false)}
            >
              取消
            </Button>
            <Button
              variant="destructive"
              disabled={pending}
              onClick={async () => {
                setPending(true);
                setError(undefined);
                try {
                  await adminApi.post(
                    `/v1/assignments/${encodeURIComponent(id)}/reset`,
                    { reason: "管理员重置环境" },
                    {
                      "Idempotency-Key": (resetKey.current ??=
                        crypto.randomUUID()),
                    },
                  );
                  setOpen(false);
                  onReset();
                  notify("环境重置已受理");
                } catch (e) {
                  setError(e instanceof Error ? e : new Error(String(e)));
                } finally {
                  setPending(false);
                }
              }}
            >
              {pending ? "重置中…" : "确认重置"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
