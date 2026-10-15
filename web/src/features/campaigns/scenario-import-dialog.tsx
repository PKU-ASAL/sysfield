import { useState } from "react";
import { Link } from "react-router-dom";
import { adminApi, ApiError } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { CampaignScenario, ScenarioList, MatchList } from "../../types";
import { useCampaign } from "./context";
import { useScenarioChange } from "./scenario-change";
import { shortRev } from "../../lib/format";
import { ResourceState } from "../../components/page";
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

export function CampaignScenarioImportDialog({
  existing,
  onClose,
  onImport,
}: {
  existing: CampaignScenario[];
  onClose: () => void;
  onImport: () => void;
}) {
  const { campaign, refresh } = useCampaign();
  const change = useScenarioChange(campaign.id, campaign.version);
  const matches = useResource(`scenario-import-matches:${campaign.id}`, () =>
    adminApi.get<MatchList>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
    ),
  );
  const [matchIDs, setMatchIDs] = useState<Set<string>>(new Set());
  const [policy, setPolicy] = useState("restore");
  const catalog = useResource("campaign-scenario-catalog", () =>
    adminApi.get<ScenarioList>("/v1/scenarios"),
  );
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const available = (catalog.data?.scenarios ?? []).filter(
    (s) =>
      !existing.some((e) => e.revision_id === s.revision_id) ||
      (matches.data?.matches ?? []).some(
        (m) =>
          !m.environments.some(
            (e) => e.scenario_revision_id === s.revision_id && !e.retired,
          ),
      ),
  );
  async function submit() {
    setPending(true);
    setError(undefined);
    try {
      await change("import", {
        scenarios: available
          .filter((s) => selected.has(s.revision_id))
          .map((s) => ({
            revision_id: s.revision_id,
            display_name: s.name || s.revision_id,
          })),
        match_ids: [...matchIDs],
        policy,
      });
      onImport();
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) {
        refresh();
        matches.refresh();
      }
      setError(cause instanceof Error ? cause : new Error(String(cause)));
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
          <DialogTitle>从全局赛题导入</DialogTitle>
          <DialogDescription>
            选择已有赛题版本，追加到本场比赛，并选择需要环境的现有对局。新环境由选手主动激活。新版本请先在
            <Link to="/admin/scenarios" className="underline">
              赛题列表
            </Link>
            中发布。
          </DialogDescription>
        </DialogHeader>
        <ResourceState resource={catalog}>
          {!available.length && (
            <p className="text-sm text-muted-foreground">
              暂无可导入的赛题版本。
            </p>
          )}
          <div className="flex max-h-80 flex-col gap-2 overflow-y-auto">
            {available.map((s) => (
              <label
                key={s.revision_id}
                className="flex items-start gap-2 rounded-md border p-3 text-sm"
              >
                <input
                  type="checkbox"
                  disabled={
                    pending ||
                    campaign.retired_scenarios?.some(
                      (r) =>
                        r.revision_id === s.revision_id &&
                        r.cleanup_state !== "complete",
                    )
                  }
                  checked={selected.has(s.revision_id)}
                  onChange={() =>
                    setSelected((current) => {
                      const next = new Set(current);
                      if (next.has(s.revision_id)) next.delete(s.revision_id);
                      else next.add(s.revision_id);
                      return next;
                    })
                  }
                />
                <span>
                  {s.name || s.revision_id}
                  <span
                    className="block font-mono text-xs text-muted-foreground"
                    title={s.revision_id}
                  >
                    {shortRev(s.revision_id)}
                  </span>
                </span>
              </label>
            ))}
          </div>
        </ResourceState>
        <fieldset disabled={pending} className="flex flex-col gap-2">
          <legend className="text-sm font-medium">现有对局</legend>
          <p className="text-sm text-muted-foreground">
            不选择对局时仅更新后续报名的赛题。已拥有该题的对局保持原状。
          </p>
          <ResourceState resource={matches}>
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                setMatchIDs(
                  new Set((matches.data?.matches ?? []).map((m) => m.id)),
                )
              }
            >
              全选
            </Button>
            <div className="max-h-40 overflow-y-auto">
              {(matches.data?.matches ?? []).map((m) => (
                <label key={m.id} className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={matchIDs.has(m.id)}
                    onChange={() =>
                      setMatchIDs((current) => {
                        const next = new Set(current);
                        if (next.has(m.id)) next.delete(m.id);
                        else next.add(m.id);
                        return next;
                      })
                    }
                  />
                  导入到{" "}
                  {campaign.teams.find((t) => t.id === m.red_team_id)?.name ||
                    m.red_team_id}
                  {m.blue_team_id
                    ? ` / ${campaign.teams.find((t) => t.id === m.blue_team_id)?.name || m.blue_team_id}`
                    : ""}
                </label>
              ))}
              {!matches.data?.matches.length && (
                <p className="text-sm text-muted-foreground">暂无现有对局。</p>
              )}
            </div>
          </ResourceState>
          <p className="text-sm font-medium">重新导入已移除版本</p>
          <label className="text-sm">
            <input
              type="radio"
              name="reimport-policy"
              checked={policy === "restore"}
              onChange={() => setPolicy("restore")}
            />{" "}
            恢复原有进度和成绩
          </label>
          <label className="text-sm">
            <input
              type="radio"
              name="reimport-policy"
              checked={policy === "fresh"}
              onChange={() => setPolicy("fresh")}
            />{" "}
            重新开始（原成绩不再计入，历史仅供审计）
          </label>
          <p className="text-sm text-muted-foreground">
            等待旧环境清理完成后才能重新导入；不会恢复旧环境或接入凭据。
          </p>
        </fieldset>
        {error && (
          <Alert variant="destructive">
            <AlertTitle>导入失败</AlertTitle>
            <AlertDescription>{error.message}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button
            disabled={
              pending ||
              !selected.size ||
              catalog.pending ||
              !!catalog.error ||
              matches.pending ||
              !!matches.error
            }
            onClick={submit}
          >
            {pending ? "导入中…" : "确认导入"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
