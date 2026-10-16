import type { BadgeVariant } from "../components/ui/badge";
import type {
  CampaignDetail,
  CampaignState,
  MatchSummary,
  Phase,
} from "../types";

export function scenarioName(
  campaign: Pick<CampaignDetail, "scenarios" | "retired_scenarios"> | undefined,
  revisionID: string,
): string {
  return (
    campaign?.scenarios.find((s) => s.revision_id === revisionID)
      ?.display_name ||
    campaign?.retired_scenarios?.find((s) => s.revision_id === revisionID)
      ?.display_name ||
    revisionID
  );
}

export function fmtTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString("zh-CN", { hour12: false });
}

export const CAMPAIGN_STATE: Record<
  CampaignState,
  { label: string; variant: BadgeVariant }
> = {
  draft: { label: "草稿", variant: "info" },
  committed: { label: "已提交", variant: "secondary" },
  open: { label: "进行中", variant: "ok" },
  closed: { label: "已关闭", variant: "warn" },
  archived: { label: "已归档", variant: "info" },
  discarded: { label: "已废弃", variant: "bad" },
};

export const PHASE: Record<Phase, { label: string; variant: BadgeVariant }> = {
  converging: { label: "收敛中", variant: "warn" },
  ready: { label: "就绪", variant: "ok" },
  failed: { label: "失败", variant: "bad" },
  gone: { label: "已消失", variant: "info" },
  queued: { label: "等待红队激活", variant: "secondary" },
};

const pad = (n: number) => String(n).padStart(2, "0");

/** Date → datetime-local 输入值（建赛表单默认时间）。 */
export function toLocalInputValue(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** datetime-local 字符串 → RFC3339（后端 time.Time 期望）。 */
export function toISO(local: string): string {
  return new Date(local).toISOString();
}

/** 内容寻址 revision id（sha256:<64 hex>）→ 短预览。 */
export function shortRev(id: string): string {
  const m = /^(sha256:[0-9a-f]{8})/.exec(id);
  return m ? `${m[1]}…` : id;
}

export function matchLabel(
  campaign: Pick<CampaignDetail, "teams" | "mode">,
  match: Pick<MatchSummary, "red_team_id" | "blue_team_id">,
): string {
  const name = (id: string) =>
    campaign.teams.find((team) => team.id === id)?.name || id;
  const red = `红队：${name(match.red_team_id)}`;
  if (!match.blue_team_id) return red;
  const blueRole = campaign.mode === "offensive" ? "蓝队观测" : "蓝队";
  return `${red} · ${blueRole}：${name(match.blue_team_id)}`;
}
