import EnvironmentResources from "../environments/resources";
import { useState } from "react";
import { Tabs } from "@base-ui/react/tabs";
import { useParams } from "react-router-dom";
import { ScoreboardView, SlaView } from "../../components/dashboard-views";
import { Page } from "../../components/page";
import { LinkButton } from "../../components/page";
import { Button } from "../../components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "../../components/ui/select";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import type { AssignmentList, MatchGroupList } from "../../types";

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
              : "查看对局，补齐已有红队的赛题环境。"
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
      {id && kind === "scoreboard" && <CampaignNextStep />}
      {id ? (
        <Tabs.Root defaultValue="scores">
          <Tabs.List aria-label="比赛概览视图" className="flex gap-2">
            <Tabs.Tab
              value="scores"
              className="rounded-md px-3 py-2 data-active:bg-muted"
            >
              成绩排名
            </Tabs.Tab>
            <Tabs.Tab
              value="resources"
              className="rounded-md px-3 py-2 data-active:bg-muted"
            >
              资源分析
            </Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="scores" className="pt-4">
            <ScoreboardView campaignId={id} />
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
  const [matchGroup, setMatchGroup] = useState("");
  const groups = useResource(
    `log-match-groups:${id ?? ""}`,
    () =>
      adminApi.get<MatchGroupList>(
        `/v1/campaigns/${encodeURIComponent(id ?? "")}/match-groups`,
      ),
    15000,
  );
  const selected =
    groups.data?.match_groups.find((group) => group.id === matchGroup) ??
    groups.data?.match_groups[0];
  const escapedID = id?.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const query = id
    ? `{topology=~${JSON.stringify(`cf-${escapedID}-.+`)}}`
    : '{topology=~".+"}';
  const explore =
    selected && id
      ? `/grafana/explore?campaign_id=${encodeURIComponent(id)}&match_group=${encodeURIComponent(selected.id)}&left=${encodeURIComponent(JSON.stringify({ datasource: { type: "loki", uid: "cyberfield-loki" }, queries: [{ refId: "A", expr: query }], range: { from: "now-1h", to: "now" } }))}`
      : "";
  return (
    <Page
      title="日志分析"
      description="使用 Grafana Explore 查询 Loki 事件流，支持按比赛、队伍、环境和事件类型筛选。"
    >
      <div className="flex flex-col gap-4 rounded-xl border bg-card p-6">
        <p className="text-sm text-muted-foreground">
          Grafana 提供 LogQL、时间范围、日志流和聚合分析。
          {id ? `当前比赛：${id}` : ""}
        </p>
        {id && groups.data && groups.data.match_groups.length > 0 && (
          <Select
            value={selected?.id ?? ""}
            onValueChange={(value) => setMatchGroup(value ?? "")}
          >
            <SelectTrigger className="w-full max-w-sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {groups.data.match_groups.map((group) => (
                <SelectItem key={group.id} value={group.id}>
                  {group.red_team_id} · {group.environments.length} 个环境
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        {id && groups.data?.match_groups.length === 0 && (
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
