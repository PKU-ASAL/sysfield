import { ImportReleaseRules } from "./import-release-rules";
import type { ReleaseRule } from "../../types";
import { Link } from "react-router-dom";
import { ScenarioRevision } from "../../components/scenario-revision";
import { errorMessage } from "../../lib/errors";
import { useState } from "react";
import { adminApi, ApiError } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { CampaignScenario, ScenarioList, MatchList } from "../../types";
import { useCampaign } from "./context";
import { AdversarialScenarioImportDialog } from "./adversarial-scenario-dialog";
import { useScenarioChange } from "./scenario-change";
import { ResourceState } from "../../components/page";
import { Button } from "@/components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";

type ImportDialogProps = {
  existing: CampaignScenario[];
  onClose: () => void;
  onImport: () => void;
};

export function CampaignScenarioImportDialog(props: ImportDialogProps) {
  const { campaign } = useCampaign();
  return campaign.mode === "adversarial" ? (
    <AdversarialScenarioImportDialog {...props} />
  ) : (
    <OffensiveScenarioImportDialog {...props} />
  );
}

function OffensiveScenarioImportDialog({
  existing,
  onClose,
  onImport,
}: ImportDialogProps) {
  const { campaign, refresh } = useCampaign();
  const change = useScenarioChange(campaign.id, campaign.version);
  const matches = useResource(`scenario-import-matches:${campaign.id}`, () =>
    adminApi.get<MatchList>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
    ),
  );
  const catalog = useResource("campaign-scenario-catalog", () =>
    adminApi.get<ScenarioList>("/v1/scenarios"),
  );
  const [matchIDs, setMatchIDs] = useState<Set<string>>(new Set());
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [releaseRules, setReleaseRules] = useState<Record<string, ReleaseRule>>(
    {},
  );
  const [policy, setPolicy] = useState("restore");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const matchRows = matches.data?.matches ?? [];
  const cleaning = new Set(
    (campaign.retired_scenarios ?? [])
      .filter((s) => s.cleanup_state === "pending")
      .map((s) => s.revision_id),
  );
  const available = (catalog.data?.scenarios ?? []).filter(
    (s) =>
      !existing.some((e) => e.revision_id === s.revision_id) ||
      matchRows.some(
        (m) =>
          !m.environments.some(
            (e) => e.scenario_revision_id === s.revision_id && !e.retired,
          ),
      ),
  );
  const chosen = available.filter(
    (s) => selected.has(s.revision_id) && !cleaning.has(s.revision_id),
  );
  const targets = matchRows.filter((m) => matchIDs.has(m.id));
  const allSelected =
    matchRows.length > 0 && targets.length === matchRows.length;
  const hasAssignedScenario = targets.some((m) =>
    chosen.some((s) =>
      m.environments.some(
        (e) => e.scenario_revision_id === s.revision_id && !e.retired,
      ),
    ),
  );
  const hasHistory = targets.some((m) =>
    chosen.some(
      (s) =>
        m.environments.some(
          (e) => e.scenario_revision_id === s.revision_id && e.retired,
        ) &&
        !m.environments.some(
          (e) => e.scenario_revision_id === s.revision_id && !e.retired,
        ),
    ),
  );
  const newEnvironments = targets.reduce(
    (count, match) =>
      count +
      chosen.filter(
        (s) =>
          !match.environments.some(
            (e) => !e.retired && e.scenario_revision_id === s.revision_id,
          ),
      ).length,
    0,
  );
  const newRosterCount = chosen.filter(
    (s) => !existing.some((e) => e.revision_id === s.revision_id),
  ).length;
  const editable = ["committed", "open"].includes(campaign.state);
  const allocationLabel = "分配队伍";
  const teamName = (id: string) =>
    campaign.teams.find((t) => t.id === id)?.name || id;
  async function submit() {
    if (
      pending ||
      !editable ||
      hasAssignedScenario ||
      !chosen.length ||
      matches.refreshing ||
      matches.error ||
      catalog.refreshing ||
      catalog.error
    )
      return;
    setPending(true);
    setError(undefined);
    try {
      await change("import", {
        scenarios: chosen.map((s) => ({
          revision_id: s.revision_id,
          display_name: s.name || s.revision_id,
          ...(releaseRules[s.revision_id]
            ? { release: releaseRules[s.revision_id] }
            : {}),
        })),
        match_ids: targets.map((m) => m.id),
        policy: hasHistory ? policy : "restore",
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
          <DialogTitle>导入赛题</DialogTitle>
          <DialogDescription>
            选择赛题和分配队伍；新增环境先保持休眠，由选手主动激活。
          </DialogDescription>
        </DialogHeader>
        <fieldset disabled={pending} className="min-w-0 space-y-2">
          <legend className="text-sm font-medium">赛题</legend>
          <ResourceState resource={catalog}>
            {!available.length && (
              <p className="text-sm text-muted-foreground">
                暂无可导入的赛题。
              </p>
            )}
            <div className="flex max-h-64 flex-col gap-2 overflow-y-auto">
              {available.map((s) => (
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
                    {s.name || s.revision_id}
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
          </ResourceState>
        </fieldset>
        <ResourceState resource={matches}>
          {matchRows.length > 0 && (
            <fieldset disabled={pending} className="min-w-0 space-y-2">
              <legend className="text-sm font-medium">{allocationLabel}</legend>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setMatchIDs(
                    allSelected
                      ? new Set()
                      : new Set(matchRows.map((m) => m.id)),
                  );
                  setPolicy("restore");
                }}
              >
                {allSelected ? "取消全选" : "全选"}
              </Button>
              <div className="grid max-h-40 gap-2 overflow-y-auto sm:grid-cols-2">
                {matchRows.map((m) => (
                  <label
                    key={m.id}
                    className="flex min-w-0 items-start gap-2 text-sm"
                  >
                    <input
                      type="checkbox"
                      checked={matchIDs.has(m.id)}
                      onChange={() => {
                        setMatchIDs((current) => {
                          const next = new Set(current);
                          if (next.has(m.id)) next.delete(m.id);
                          else next.add(m.id);
                          return next;
                        });
                        setPolicy("restore");
                      }}
                    />
                    <span className="min-w-0 break-words">
                      {teamName(m.red_team_id)}
                      {m.blue_team_id ? ` / ${teamName(m.blue_team_id)}` : ""}
                    </span>
                  </label>
                ))}
              </div>
              {targets.length === 0 && (
                <p className="text-sm text-muted-foreground">
                  不选队伍时，仅供后续报名使用。
                </p>
              )}
            </fieldset>
          )}
        </ResourceState>
        {!catalog.refreshing &&
          !catalog.error &&
          !matches.refreshing &&
          !matches.error &&
          chosen.length > 0 && (
            <div role="status" className="flex flex-col gap-2 text-sm">
              <p>比赛赛题清单新增 {newRosterCount} 个版本。</p>
              <p>
                {targets.length === 0
                  ? "当前对局不新增环境；新增赛题供后续报名使用。"
                  : `为 ${targets.length} 个对局新增 ${newEnvironments} 个休眠环境；未选中的对局不变。`}
              </p>
              <p>
                {hasHistory
                  ? policy === "restore"
                    ? "恢复所选环境最近一次历史进度、成绩及重置用量，同一目标不重复奖励。"
                    : "所选环境重新开始，旧成绩不计入，旧历史对选手隐藏；管理员审计记录保留。"
                  : "新增环境使用新的运行身份，不自动恢复旧接入。"}
              </p>
            </div>
          )}
        {cleaning.size > 0 && (
          <p className="text-sm text-muted-foreground">
            清理中的版本暂不可导入。完成后重新打开此窗口。{" "}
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
        {!editable && <p role="status">当前比赛状态不能变更赛题。</p>}
        {hasAssignedScenario && (
          <p role="status" className="text-sm text-muted-foreground">
            所选队伍已分配部分赛题，请调整选择。
          </p>
        )}
        {hasHistory && (
          <fieldset disabled={pending} className="flex flex-col gap-2">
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
              重新开始
              <span className="text-muted-foreground">原成绩不计入</span>
            </label>
          </fieldset>
        )}
        {error && (
          <Alert variant="destructive">
            <AlertTitle>导入失败</AlertTitle>
            <AlertDescription>{errorMessage(error)}</AlertDescription>
          </Alert>
        )}
        <ImportReleaseRules
          selected={chosen.map((s) => ({
            revision_id: s.revision_id,
            display_name: s.name || s.revision_id,
          }))}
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
              pending ||
              !editable ||
              !chosen.length ||
              hasAssignedScenario ||
              catalog.refreshing ||
              !!catalog.error ||
              matches.refreshing ||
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
