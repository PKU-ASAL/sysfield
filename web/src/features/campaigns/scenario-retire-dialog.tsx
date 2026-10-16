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
            {campaign.mode === "adversarial"
              ? "将移除所有对局中的该赛题环境。"
              : "将同时移除各队的赛题环境。"}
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
