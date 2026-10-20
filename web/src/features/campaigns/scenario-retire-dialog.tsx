import { Link } from "react-router-dom";
import { ResourceState } from "../../components/page";
import { errorMessage } from "../../lib/errors";
import { useState } from "react";
import { adminApi, ApiError } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { CampaignScenario, MatchList } from "../../types";
import { useCampaign } from "./context";
import { useScenarioChange } from "./scenario-change";
import { Button } from "../../components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "../../components/ui/alert";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "../../components/ui/dialog";

export function ScenarioRetireDialog({
  scenario,
  onClose,
  onRemoved,
}: {
  scenario: CampaignScenario;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const { campaign, refresh } = useCampaign();
  const change = useScenarioChange(campaign.id, campaign.version);
  const matches = useResource(`scenario-removal-matches:${campaign.id}`, () =>
    adminApi.get<MatchList>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
    ),
  );
  const [policy, setPolicy] = useState("keep");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const [blockers, setBlockers] = useState<
    { match_id: string; assignment_id: string }[]
  >([]);
  const affected = (matches.data?.matches ?? [])
    .map((match) => ({
      match,
      environments: match.environments.filter(
        (e) => e.scenario_revision_id === scenario.revision_id && !e.retired,
      ),
    }))
    .filter((row) => row.environments.length > 0);
  const editable = ["committed", "open"].includes(campaign.state);
  const unavailable =
    matches.pending || !!matches.error || !matches.data || !editable;
  async function remove() {
    if (pending || unavailable) return;
    setPending(true);
    setError(undefined);
    setBlockers([]);
    try {
      await change("retire", { revision_id: scenario.revision_id, policy });
      onRemoved();
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error(String(cause)));
      if (cause instanceof ApiError && cause.status === 409) {
        const details = cause.details as
          | { blockers?: { match_id: string; assignment_id: string }[] }
          | undefined;
        setBlockers(details?.blockers ?? []);
        refresh();
        matches.refresh();
      }
    } finally {
      setPending(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <DialogContent
        showCloseButton={!pending}
        className="max-h-[90vh] overflow-y-auto"
      >
        <DialogHeader>
          <DialogTitle>移除 {scenario.display_name}？</DialogTitle>
          <DialogDescription>
            {campaign.mode === "adversarial"
              ? "将移除所有对局中的该赛题环境。"
              : "将同时移除各队的赛题环境。"}
          </DialogDescription>
        </DialogHeader>
        <ResourceState resource={matches}>
          {!matches.pending && !matches.error && matches.data && (
            <div
              className="flex flex-col gap-2 text-sm"
              aria-label="移除影响范围"
            >
              <p>
                影响 {affected.length} 个对局、
                {affected.reduce(
                  (count, row) => count + row.environments.length,
                  0,
                )}{" "}
                个当前环境。
              </p>
              <p>
                范围为整场比赛。移除后选手不能再访问该题及其观测；管理员仍可查看历史。只有环境停止且暂停、重置完成后才能移除。
              </p>
              <p>
                移除后异步清理资源，清理完成前不能重新导入相同版本。此处为当前快照，最终结果以服务端检查为准。
              </p>
            </div>
          )}
        </ResourceState>
        {!editable && <p role="status">当前比赛状态不能变更赛题。</p>}
        <fieldset
          disabled={pending || unavailable}
          className="flex flex-col gap-3"
        >
          <label className="text-sm">
            <input
              type="radio"
              name="retire-policy"
              checked={policy === "keep"}
              onChange={() => setPolicy("keep")}
            />{" "}
            保留成绩
          </label>
          <label className="text-sm">
            <input
              type="radio"
              name="retire-policy"
              checked={policy === "hide"}
              onChange={() => setPolicy("hide")}
            />{" "}
            不计成绩
          </label>
        </fieldset>
        <p role="status" className="text-sm text-muted-foreground">
          {policy === "keep"
            ? "该题已有成绩继续计入排行榜。"
            : "该题已有成绩不再计入排行榜，历史记录仍保留供管理员审计。"}
        </p>
        {error && (
          <Alert variant="destructive">
            <AlertTitle>移除失败</AlertTitle>
            <AlertDescription>{errorMessage(error)}</AlertDescription>
            {blockers.map((b) => {
              const m = matches.data?.matches.find(
                (item) => item.id === b.match_id,
              );
              return (
                <p key={b.assignment_id} className="text-sm">
                  {campaign.teams.find((t) => t.id === m?.red_team_id)?.name ||
                    m?.red_team_id ||
                    b.match_id}{" "}
                  · {b.assignment_id}
                  <Link
                    className="block break-all underline"
                    to={`/admin/campaigns/${encodeURIComponent(campaign.id)}/environments/${encodeURIComponent(b.assignment_id)}`}
                    onClick={onClose}
                  >
                    查看环境 {b.assignment_id}
                  </Link>
                </p>
              );
            })}
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button
            variant="destructive"
            disabled={pending || unavailable}
            onClick={remove}
          >
            {pending ? "移除中…" : "确认移除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
