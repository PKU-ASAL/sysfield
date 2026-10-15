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
  async function remove() {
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
      <DialogContent showCloseButton={!pending}>
        <DialogHeader>
          <DialogTitle>移除 {scenario.display_name}？</DialogTitle>
          <DialogDescription>
            从本场比赛和全部对局移除，全局版本仍保留。如果任何队伍正在使用、重置或暂停此题，将拒绝移除。环境清理在后台完成。
          </DialogDescription>
        </DialogHeader>
        <fieldset disabled={pending} className="flex flex-col gap-3">
          <label className="text-sm">
            <input
              type="radio"
              name="retire-policy"
              checked={policy === "keep"}
              onChange={() => setPolicy("keep")}
            />{" "}
            保留成绩和历史
          </label>
          <label className="text-sm">
            <input
              type="radio"
              name="retire-policy"
              checked={policy === "hide"}
              onChange={() => setPolicy("hide")}
            />{" "}
            不计成绩并隐藏历史（保留审计记录）
          </label>
        </fieldset>
        {error && (
          <Alert variant="destructive">
            <AlertTitle>移除失败</AlertTitle>
            <AlertDescription>{error.message}</AlertDescription>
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
                </p>
              );
            })}
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button variant="destructive" disabled={pending} onClick={remove}>
            {pending ? "移除中…" : "确认移除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
