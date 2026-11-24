import { TeamProgress } from "../participants/team-progress";
import EnvironmentResources from "../environments/resources";
import { useEffect, useState } from "react";
import { Tabs } from "@base-ui/react/tabs";
import { useParams, useSearchParams } from "react-router-dom";
import { overviewQuery } from "./overview-query";
import { ScoreboardView, SlaView } from "../../components/dashboard-views";
import { Page } from "../../components/page";
import { LinkButton } from "../../components/page";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import { matchLabel } from "../../lib/format";
import type { AssignmentList, MatchList } from "../../types";

function CampaignScoringPolicy() {
  const { campaign } = useCampaign();
  if (campaign.state === "draft" || campaign.state === "committed") return null;
  const policy = campaign.scoring_policy;
  return (
    <details className="text-sm text-muted-foreground">
      <summary className="w-fit cursor-pointer">
        计分策略：
        {policy?.mode === "locked_exponential" ? "解出时锁分" : "固定分"} ·
        计分规则
      </summary>
      {policy?.mode === "locked_exponential" ? (
        <p className="mt-2">
          最低分为基础分的 {policy.minimum_percent}%。每有{" "}
          {policy.half_life_teams}{" "}
          队解出同一目标，高于最低分的部分减半，最终奖励四舍五入。以基础分 100
          分为例，首队得 100 分；已有 {policy.half_life_teams}{" "}
          队解出时，下一队得 {Math.round((100 + policy.minimum_percent) / 2)}{" "}
          分。已得奖励保持锁定。
        </p>
      ) : (
        <p className="mt-2">
          奖励等于目标基础分。例如基础分为 100 分时，每支队伍首次解出该目标都得
          100 分。
        </p>
      )}
    </details>
  );
}
function CampaignNextStep() {
  const { campaign } = useCampaign();
  const assignments = useResource(
    `assignments:${campaign.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/assignments`,
      ),
    15000,
  );
  if (
    !["committed", "open"].includes(campaign.state) ||
    assignments.data?.assignments.length !== 0
  ) {
    return null;
  }
  const hasTeams = campaign.teams.length > 0;
  const action = !hasTeams
    ? "添加队伍"
    : campaign.mode === "adversarial"
      ? "新建对局"
      : "查看对局";
  return (
    <section className="flex flex-wrap items-center justify-between gap-3 border-y py-4">
      <div>
        <h2 className="text-sm font-medium">
          {hasTeams
            ? campaign.mode === "adversarial"
              ? "下一步：创建红蓝对局"
              : "环境记录尚未生成"
            : "下一步：添加队伍"}
        </h2>
        <p className="text-sm text-muted-foreground">
          {hasTeams
            ? campaign.mode === "adversarial"
              ? "选择固定红蓝配对和赛题后，环境会出现在列表中。"
              : "请检查队伍和赛题配置。"
            : "先添加参赛队伍。"}
        </p>
      </div>
      <LinkButton
        to={campaignUrl(campaign.id, hasTeams ? "matches" : "participants")}
      >
        {action}
      </LinkButton>
    </section>
  );
}

export function DashboardEntry({
  kind,
}: {
  kind: "scoreboard" | "availability";
}) {
  const { id } = useParams();
  const [params, setParams] = useSearchParams();
  const requested = params.get("view");
  const view =
    requested === "progress" || requested === "resources"
      ? requested
      : "scores";
  const team = params.get("team") || "";
  return kind === "scoreboard" ? (
    <Page
      actions={
        id ? (
          <LinkButton
            to={`/admin/campaigns/${encodeURIComponent(id)}/announcements`}
          >
            管理公告
          </LinkButton>
        ) : undefined
      }
      title={id ? "比赛概览" : "比赛榜单"}
      description={
        id ? "当前比赛的队伍成绩与得分趋势。" : "查看各场比赛的成绩与趋势。"
      }
    >
      {id && kind === "scoreboard" && (
        <>
          <CampaignScoringPolicy />
          <CampaignNextStep />
        </>
      )}
      {id ? (
        <Tabs.Root
          value={view}
          onValueChange={(value) =>
            setParams(overviewQuery(params, { view: String(value) }))
          }
        >
          <Tabs.List aria-label="比赛概览视图" className="flex gap-2">
            <Tabs.Tab
              value="scores"
              className="rounded-md px-3 py-2 data-active:bg-muted"
            >
              成绩排名
            </Tabs.Tab>
            <Tabs.Tab
              value="progress"
              className="rounded-md px-3 py-2 data-active:bg-muted"
            >
              队伍进度
            </Tabs.Tab>
            <Tabs.Tab
              value="resources"
              className="rounded-md px-3 py-2 data-active:bg-muted"
            >
              资源分析
            </Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="scores" className="pt-4">
            <ScoreboardView campaignId={id} interactive />
          </Tabs.Panel>
          <Tabs.Panel value="progress" className="pt-4">
            <TeamProgress key={`${id}:${team}`} initialTeam={team} />
          </Tabs.Panel>
          <Tabs.Panel value="resources" className="pt-4">
            <EnvironmentResources campaignId={id} />
          </Tabs.Panel>
        </Tabs.Root>
      ) : (
        <ScoreboardView />
      )}
    </Page>
  ) : (
    <Page
      title="服务状态"
      description={
        id
          ? "当前比赛的服务采样与可用性，每 30 秒自动更新。"
          : "选择比赛，查看服务采样与可用性。"
      }
    >
      <SlaView campaignId={id} />
    </Page>
  );
}
export function ScoreboardPage() {
  return <DashboardEntry kind="scoreboard" />;
}
export function AvailabilityPage() {
  return <DashboardEntry kind="availability" />;
}

export function LogsPage() {
  const { id } = useParams();
  const { campaign } = useCampaign();
  const [matchID, setMatchID] = useState("");
  const [wholeCampaign, setWholeCampaign] = useState(false);
  const groups = useResource(
    `log-matches:${id ?? ""}`,
    () =>
      adminApi.get<MatchList>(
        `/v1/campaigns/${encodeURIComponent(id ?? "")}/matches`,
      ),
    15000,
  );
  const selected =
    groups.data?.matches.find((group) => group.id === matchID) ??
    groups.data?.matches[0];
  const selectedID = selected?.id;
  useEffect(() => {
    if (selectedID && selectedID !== matchID) setMatchID(selectedID);
  }, [selectedID, matchID]);
  const matchOptions = (groups.data?.matches ?? []).map((group) => ({
    value: group.id,
    label: `${matchLabel(campaign, group)} · ${group.environments.length} 个环境`,
  }));
  const escapedID = id?.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const query = id
    ? `{topology=~${JSON.stringify(`cf-${escapedID}-.+`)}}`
    : '{topology=~".+"}';
  const explore =
    selected && id
      ? `/grafana/explore?campaign_id=${encodeURIComponent(id)}&match_id=${encodeURIComponent(selected.id)}&left=${encodeURIComponent(JSON.stringify({ datasource: { type: "loki", uid: "sysfield-loki" }, queries: [{ refId: "A", expr: query }], range: wholeCampaign ? { from: String(Date.parse(campaign.window_open_at)), to: String(Math.min(Date.now(), Date.parse(campaign.window_close_at))) } : { from: "now-1h", to: "now" } }))}`
      : "";
  return (
    <Page
      title="日志分析"
      description="使用 Grafana Explore 查询 Loki 事件流，支持按比赛、队伍、环境和事件类型筛选。"
    >
      <div className="flex flex-col gap-4 rounded-xl border bg-card p-6">
        <p className="text-sm text-muted-foreground">
          Grafana 提供
          LogQL、时间范围、日志流和聚合分析。每次仅查询所选对局，包含其各环境及重置前后的历史代次；默认最近一小时，查看重置前日志请在
          Explore 扩大时间范围。在线结果以 Loki
          保留的数据为准，不能据此判断规范归档完整。
          {id ? `当前比赛：${id}` : ""}
        </p>
        {id && groups.data && groups.data.matches.length > 0 && (
          <Select
            items={matchOptions}
            value={selected?.id ?? ""}
            onValueChange={(value) => setMatchID(value ?? "")}
          >
            <SelectTrigger aria-label="对局" className="w-full max-w-sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {matchOptions.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={wholeCampaign}
            onChange={(event) => setWholeCampaign(event.target.checked)}
          />
          查询整个比赛时间窗（包含重置前日志）
        </label>
        {id && groups.data?.matches.length === 0 && (
          <p className="text-sm text-muted-foreground">当前比赛暂无对局。</p>
        )}
        {groups.error && (
          <p className="text-sm text-destructive">对局加载失败。</p>
        )}
        <Button
          disabled={!explore}
          nativeButton={false}
          role="link"
          render={<a href={explore} target="_blank" rel="noreferrer" />}
        >
          打开 Grafana Explore
        </Button>
      </div>
    </Page>
  );
}
