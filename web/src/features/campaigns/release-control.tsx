import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { adminApi, ApiError } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { notify } from "../../lib/notify";
import { useResource } from "../../hooks/use-resource";
import type {
  AssignmentList,
  BuildScenario,
  CampaignDetail,
  ReleaseMode,
} from "../../types";
import { ReleaseRules, defaultRelease, releaseModes } from "./release-rules";
export function ReleaseControl({
  campaign,
  refresh,
}: {
  campaign: CampaignDetail;
  refresh: () => void;
}) {
  const [selected, setSelected] = useState<string[]>([]);
  const [mode, setMode] = useState<ReleaseMode>("auto");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [blockers, setBlockers] = useState<string[]>([]);
  const [editing, setEditing] = useState<{
    version: number;
    scenarios: BuildScenario[];
  }>();
  const previous = useRef<{ payload: string; key: string; version: number }>();
  const rows = useResource(
    `release-environments:${campaign.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/assignments`,
      ),
    15000,
  );
  const pending = (rows.data?.assignments ?? []).filter(
    (a) => (a.suspend_pending || a.release?.closing) && !a.retired,
  );
  const rulesStale = !!editing && editing.version !== campaign.version;
  async function change(rules: boolean) {
    const body = rules
      ? {
          scenarios: editing?.scenarios.map((s) => ({
            revision_id: s.revision_id,
            release: s.release ?? defaultRelease(),
          })),
        }
      : { revision_ids: selected, mode };
    const payload = JSON.stringify({ ...body, reason, rules });
    if (previous.current?.payload !== payload)
      previous.current = {
        payload,
        key: crypto.randomUUID(),
        version: rules ? editing!.version : campaign.version,
      };
    setBusy(true);
    setError("");
    setBlockers([]);
    try {
      const request = {
        ...body,
        reason,
        expected_version: previous.current.version,
        idempotency_key: previous.current.key,
      };
      const path = `/v1/campaigns/${encodeURIComponent(campaign.id)}/scenario-release${rules ? "-rules" : ""}`;
      if (rules) await adminApi.put(path, request);
      else await adminApi.post(path, request);
      previous.current = undefined;
      setEditing(undefined);
      refresh();
      rows.refresh();
      notify("发布策略已受理；现有接入和环境的关闭进度请查看下方状态");
    } catch (e) {
      setError(errorMessage(e));
      if (e instanceof ApiError && e.status === 409) {
        const details = e.details as { blockers?: unknown } | undefined;
        setBlockers(
          Array.isArray(details?.blockers)
            ? details.blockers.filter(
                (id): id is string => typeof id === "string",
              )
            : [],
        );
        previous.current = undefined;
        refresh();
      }
    } finally {
      setBusy(false);
    }
  }
  if (!["committed", "open"].includes(campaign.state)) return null;
  return (
    <section
      className="space-y-4 rounded-lg border p-4"
      aria-label="赛题发布控制"
    >
      <h2 className="font-semibold">赛题发布控制</h2>
      <p className="text-sm text-muted-foreground">
        统一作用于本比赛所有相关对局和之后加入的队伍。关闭会撤销接入与 Agent
        凭证，不清除成绩；开放后由选手主动切换并重新领取凭证。
      </p>
      <div className="space-y-2">
        {campaign.scenarios.map((s) => (
          <label
            className="flex flex-wrap items-center gap-2 text-sm"
            key={s.revision_id}
          >
            <input
              type="checkbox"
              disabled={busy}
              aria-label={`选择发布 ${s.display_name}`}
              checked={selected.includes(s.revision_id)}
              onChange={(e) =>
                setSelected(
                  e.target.checked
                    ? [...selected, s.revision_id]
                    : selected.filter((id) => id !== s.revision_id),
                )
              }
            />
            <span>{s.display_name}</span>
            <span className="text-muted-foreground">
              {
                releaseModes.find(
                  (m) => m.value === (s.release?.mode ?? "auto"),
                )?.label
              }
            </span>
            {!!s.release?.prerequisite_revision_ids.length && (
              <span>
                前置：
                {s.release.prerequisite_revision_ids
                  .map(
                    (id) =>
                      campaign.scenarios.find((p) => p.revision_id === id)
                        ?.display_name ?? id,
                  )
                  .join("、")}
              </span>
            )}
          </label>
        ))}
      </div>
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() =>
            setSelected(campaign.scenarios.map((s) => s.revision_id))
          }
        >
          全选
        </Button>
        <select
          aria-label="批量发布模式"
          className="rounded border bg-background p-2 text-sm"
          disabled={busy}
          value={mode}
          onChange={(e) => setMode(e.target.value as ReleaseMode)}
        >
          {releaseModes.map((m) => (
            <option value={m.value} key={m.value}>
              {m.label}
            </option>
          ))}
        </select>
        {campaign.state === "committed" && (
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() =>
              setEditing({
                version: campaign.version,
                scenarios: campaign.scenarios.map((s) => ({
                  ...s,
                  release: s.release ?? defaultRelease(),
                })),
              })
            }
          >
            编辑顺序与前置关系
          </Button>
        )}
      </div>
      <Input
        aria-label="发布操作原因"
        placeholder="填写操作原因（必填）"
        maxLength={2000}
        value={reason}
        disabled={busy}
        onChange={(e) => setReason(e.target.value)}
      />
      {editing && (
        <>
          <ReleaseRules
            scenarios={editing.scenarios}
            disabled={busy}
            onChange={(scenarios) => setEditing({ ...editing, scenarios })}
          />
          <Button
            disabled={busy || !reason.trim() || rulesStale}
            onClick={() => void change(true)}
          >
            保存顺序与规则
          </Button>
          <Button
            variant="ghost"
            disabled={busy}
            onClick={() => setEditing(undefined)}
          >
            取消编辑
          </Button>
        </>
      )}
      {rulesStale && (
        <p role="alert" className="text-sm text-destructive">
          比赛配置已变化，请取消编辑并重新读取规则后再保存。
        </p>
      )}
      {!editing && (
        <Button
          disabled={busy || !selected.length || !reason.trim()}
          variant={mode === "force_closed" ? "destructive" : "default"}
          onClick={() => void change(false)}
        >
          {busy ? "提交中…" : `确认应用到 ${selected.length} 道赛题`}
        </Button>
      )}
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {blockers.length > 0 && (
        <ul
          aria-label="阻塞发布的重置环境"
          className="list-inside list-disc text-sm"
        >
          {blockers.map((id) => (
            <li key={id}>
              <Link
                className="underline"
                to={`/admin/campaigns/${encodeURIComponent(campaign.id)}/environments/${encodeURIComponent(id)}`}
              >
                {id}
              </Link>
            </li>
          ))}
        </ul>
      )}
      {rows.error ? (
        <p role="alert">
          无法读取关闭进度，请刷新重试。
          <Button size="sm" variant="ghost" onClick={rows.refresh}>
            刷新
          </Button>
        </p>
      ) : (
        <p role="status" className="text-sm">
          {rows.pending && !rows.data
            ? "正在读取关闭进度…"
            : pending.length
              ? `${pending.length} 个环境仍在关闭/清理中；尚不能确认全部断连。`
              : "当前没有待完成的环境暂停。"}
        </p>
      )}
    </section>
  );
}
