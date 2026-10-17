import { useState } from "react";
import { adminApi, ApiError } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { matchLabel, shortRev } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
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
import type { CampaignScenario, MatchSummary, ScenarioList } from "../../types";
import { useCampaign } from "./context";
import { useScenarioChange } from "./scenario-change";

type Callbacks = { onClose: () => void; onImport: () => void };

export function AdversarialScenarioImportDialog(props: Callbacks) {
  const { campaign } = useCampaign();
  const catalog = useResource("campaign-scenario-catalog", () =>
    adminApi.get<ScenarioList>("/v1/scenarios"),
  );
  const choices = (catalog.data?.scenarios ?? [])
    .filter(
      (s) =>
        !campaign.scenarios.some(
          (current) => current.revision_id === s.revision_id,
        ),
    )
    .map((s) => ({
      revision_id: s.revision_id,
      display_name: s.name || s.revision_id,
    }));
  return (
    <ScenarioChangeDialog
      {...props}
      choices={choices}
      loading={catalog.pending}
      loadError={catalog.error}
      loadingContent={<ResourceState resource={catalog}>{null}</ResourceState>}
    />
  );
}

export function MatchScenarioAddDialog({
  match,
  onConflict,
  ...props
}: Callbacks & { match: MatchSummary; onConflict: () => void }) {
  const { campaign } = useCampaign();
  const choices = campaign.scenarios.filter(
    (s) =>
      !match.environments.some(
        (e) => e.scenario_revision_id === s.revision_id && !e.retired,
      ),
  );
  return (
    <ScenarioChangeDialog
      {...props}
      match={match}
      choices={choices}
      onConflict={onConflict}
    />
  );
}

function ScenarioChangeDialog({
  choices,
  match,
  loading = false,
  loadError,
  loadingContent,
  onClose,
  onImport,
  onConflict,
}: Callbacks & {
  choices: CampaignScenario[];
  match?: MatchSummary;
  loading?: boolean;
  loadError?: Error;
  loadingContent?: React.ReactNode;
  onConflict?: () => void;
}) {
  const { campaign, refresh } = useCampaign();
  const change = useScenarioChange(campaign.id, campaign.version);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [policy, setPolicy] = useState("restore");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const cleaning = new Set(
    (campaign.retired_scenarios ?? [])
      .filter((s) => s.cleanup_state === "pending")
      .map((s) => s.revision_id),
  );
  const chosen = choices.filter(
    (s) => selected.has(s.revision_id) && !cleaning.has(s.revision_id),
  );
  const hasHistory =
    !!match &&
    chosen.some((s) =>
      match.environments.some(
        (e) => e.scenario_revision_id === s.revision_id && e.retired,
      ),
    );
  const editable = ["committed", "open"].includes(campaign.state);
  const title = match ? "添加赛题" : "导入赛题";
  async function submit() {
    setPending(true);
    setError(undefined);
    try {
      await change("import", {
        scenarios: chosen.map(({ revision_id, display_name }) => ({
          revision_id,
          display_name,
        })),
        match_ids: match ? [match.id] : [],
        policy: hasHistory ? policy : "restore",
      });
      onImport();
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) {
        refresh();
        onConflict?.();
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
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {match ? matchLabel(campaign, match) : "导入后，在对局中添加赛题。"}
          </DialogDescription>
        </DialogHeader>
        {loadingContent}
        {!loading && !loadError && (
          <fieldset
            disabled={pending || !editable}
            className="min-w-0 space-y-2"
          >
            <legend className="text-sm font-medium">赛题</legend>
            {!choices.length && (
              <p className="text-sm text-muted-foreground">
                {match ? "暂无可添加的赛题。" : "暂无可导入的赛题。"}
              </p>
            )}
            <div className="flex max-h-64 flex-col gap-2 overflow-y-auto">
              {choices.map((s) => (
                <label
                  key={s.revision_id}
                  className="flex min-w-0 items-start gap-2 rounded-md border p-3 text-sm"
                >
                  <input
                    type="checkbox"
                    disabled={cleaning.has(s.revision_id)}
                    checked={selected.has(s.revision_id)}
                    onChange={() => {
                      setSelected((current) => {
                        const next = new Set(current);
                        if (next.has(s.revision_id)) next.delete(s.revision_id);
                        else next.add(s.revision_id);
                        return next;
                      });
                      setPolicy("restore");
                    }}
                  />
                  <span className="min-w-0 flex-1 break-words">
                    {s.display_name}
                    <span
                      className="block font-mono text-xs text-muted-foreground"
                      title={s.revision_id}
                    >
                      {shortRev(s.revision_id)}
                    </span>
                  </span>
                  {cleaning.has(s.revision_id) && (
                    <span className="shrink-0 text-xs text-muted-foreground">
                      清理中…
                    </span>
                  )}
                </label>
              ))}
            </div>
          </fieldset>
        )}
        {hasHistory && (
          <fieldset
            disabled={pending || !editable}
            className="flex flex-col gap-2"
          >
            <legend className="text-sm font-medium">历史进度</legend>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="radio"
                name="reimport-policy"
                checked={policy === "restore"}
                onChange={() => setPolicy("restore")}
              />
              恢复进度和成绩
            </label>
            <label className="flex flex-wrap items-center gap-2 text-sm">
              <input
                type="radio"
                name="reimport-policy"
                checked={policy === "fresh"}
                onChange={() => setPolicy("fresh")}
              />
              重新开始{" "}
              <span className="text-muted-foreground">原成绩不计入</span>
            </label>
          </fieldset>
        )}
        {error && (
          <Alert variant="destructive">
            <AlertTitle>{match ? "添加失败" : "导入失败"}</AlertTitle>
            <AlertDescription>{errorMessage(error)}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button
            disabled={
              pending || !editable || !chosen.length || loading || !!loadError
            }
            onClick={submit}
          >
            {pending
              ? match
                ? "添加中…"
                : "导入中…"
              : match
                ? "确认添加"
                : "确认导入"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
