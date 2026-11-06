import { ImportReleaseRules } from "./import-release-rules";
import type { ReleaseRule } from "../../types";
import { Link } from "react-router-dom";
import { ScenarioRevision } from "../../components/scenario-revision";
import { useState } from "react";
import { adminApi, ApiError } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { matchLabel } from "../../lib/format";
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
import type {
  CampaignScenario,
  MatchSummary,
  ScenarioList,
  ScenarioSummary,
} from "../../types";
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
      substrate: s.substrate,
      published_at: s.published_at,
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
  const catalog = useResource("campaign-scenario-catalog", () =>
    adminApi.get<ScenarioList>("/v1/scenarios"),
  );
  const revisions = new Map(
    catalog.data?.scenarios.map((scenario) => [scenario.revision_id, scenario]),
  );
  const choices = campaign.scenarios
    .filter(
      (s) =>
        !match.environments.some(
          (e) => e.scenario_revision_id === s.revision_id && !e.retired,
        ),
    )
    .map((s) => ({
      ...s,
      substrate: revisions.get(s.revision_id)?.substrate,
      published_at: revisions.get(s.revision_id)?.published_at,
    }));
  return (
    <ScenarioChangeDialog
      {...props}
      match={match}
      choices={choices}
      onConflict={onConflict}
      loading={catalog.pending}
      loadError={catalog.error}
      loadingContent={<ResourceState resource={catalog}>{null}</ResourceState>}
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
  choices: (CampaignScenario &
    Pick<ScenarioSummary, "substrate" | "published_at">)[];
  match?: MatchSummary;
  loading?: boolean;
  loadError?: Error;
  loadingContent?: React.ReactNode;
  onConflict?: () => void;
}) {
  const { campaign, refresh } = useCampaign();
  const change = useScenarioChange(campaign.id, campaign.version);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [releaseRules, setReleaseRules] = useState<Record<string, ReleaseRule>>(
    {},
  );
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
    if (pending || !editable || !chosen.length || loading || loadError) return;
    setPending(true);
    setError(undefined);
    try {
      await change("import", {
        scenarios: chosen.map(({ revision_id, display_name }) => ({
          revision_id,
          display_name,
          ...(releaseRules[revision_id]
            ? { release: releaseRules[revision_id] }
            : {}),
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
                    <ScenarioRevision scenario={s} />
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
        {!loading && !loadError && chosen.length > 0 && (
          <div role="status" className="flex flex-col gap-2 text-sm">
            <p>
              {match
                ? `为当前对局新增 ${chosen.length} 个休眠环境，其他对局不变。`
                : `比赛赛题清单新增 ${chosen.length} 个版本，当前对局不新增环境。`}
            </p>
            <p>
              {!match
                ? "导入完成后，请到对局页选择目标对局，再通过“添加赛题”分配环境。"
                : hasHistory
                  ? policy === "restore"
                    ? "恢复最近一次历史进度、成绩及重置用量，同一目标不重复奖励。"
                    : "重新开始，旧成绩不计入，旧历史对选手隐藏；管理员审计记录保留。"
                  : "固定红蓝席位不变，新环境由选手主动激活。"}
            </p>
          </div>
        )}
        {cleaning.size > 0 && (
          <p className="text-sm text-muted-foreground">
            清理中的版本暂不可导入。清理完成后重新打开此窗口。{" "}
            {!pending && (
              <Link
                className="underline"
                to={`/admin/campaigns/${encodeURIComponent(campaign.id)}/environments`}
                onClick={onClose}
              >
                查看环境清理状态
              </Link>
            )}
          </p>
        )}
        {!match && !pending && (
          <Link
            className="text-sm underline"
            to={`/admin/campaigns/${encodeURIComponent(campaign.id)}/matches`}
            onClick={onClose}
          >
            前往对局管理
          </Link>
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
        <ImportReleaseRules
          selected={chosen}
          existing={campaign.scenarios}
          rules={releaseRules}
          onChange={setReleaseRules}
          disabled={pending}
        />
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
