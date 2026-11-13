import { useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import type {
  CampaignList,
  CampaignDetail,
  ScoreboardHistory,
  ScoreboardList,
} from "../../types";
import {
  Card,
  CardContent,
  CardAction,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ScoreTrend } from "../../components/score-trend";
import { Blank, Choice, Refresh, ResourceState } from "../../components/page";
import { useOptionalCampaign } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";

export default function ScoreboardView({
  campaignId,
  contestant,
}: {
  campaignId?: string;
  contestant?: boolean;
}) {
  const [params, setParams] = useSearchParams();
  const client = api;
  const endpoint = contestant ? "/v1/contestant/scoreboard" : "/v1/scoreboard";
  const filter = campaignId ?? params.get("campaign") ?? "";
  const standings = useResource(
    `standings:${contestant ? "contestant" : "admin"}:${filter}`,
    () => client.get<ScoreboardList>(endpoint),
  );
  const history = useResource(
    `history:${contestant ? "contestant" : "admin"}:${filter}`,
    () => client.get<ScoreboardHistory>(`${endpoint}/history`),
  );
  const campaignContext = useOptionalCampaign();
  const campaigns = useResource(
    `scoreboard-campaigns:${contestant ? "contestant" : "admin"}:${campaignContext?.campaign.id ?? "global"}`,
    () =>
      contestant || campaignContext
        ? Promise.resolve({ campaigns: [] } as CampaignList)
        : api.get<CampaignList>("/v1/campaigns"),
  );
  const rosterIDs = filter
    ? [filter]
    : (campaigns.data?.campaigns ?? []).map((c) => c.id);
  const roster = useResource(
    `scoreboard-roster:${contestant ? "contestant" : "admin"}:${campaignContext?.campaign.id ?? ""}:${JSON.stringify(rosterIDs)}`,
    async () => {
      if (contestant || campaignContext) return [] as CampaignDetail[];
      return Promise.all(
        rosterIDs.map((id) =>
          api.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`),
        ),
      );
    },
  );
  const campaignRosters = campaignContext
    ? [campaignContext.campaign]
    : (roster.data ?? []);
  const names = new Map<string, string>(
    campaignRosters.flatMap((c) =>
      c.teams.map((t) => [`[${c.id}] ${t.id}`, t.name || t.id] as const),
    ),
  );
  const displayName = (name: string) => names.get(name) ?? name;
  const filtered = (standings.data?.standings ?? []).filter(
    (s) => !filter || s.campaign_id === filter,
  );
  const series = (history.data?.series ?? [])
    .filter((s) => !filter || s.campaign_id === filter)
    .map((s) => ({ ...s, name: displayName(s.name) }));
  const refresh = () => {
    standings.refresh();
    history.refresh();
    roster.refresh();
    campaigns.refresh();
    campaignContext?.refresh();
  };

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Card>
        <CardHeader className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <CardTitle>得分趋势</CardTitle>
            <CardDescription>
              队伍累计得分，悬停或使用方向键查看。
            </CardDescription>
          </div>
          <CardAction className="flex flex-wrap items-center gap-3">
            {!campaignId && (
              <ResourceState resource={campaigns}>
                <Choice
                  label="筛选比赛"
                  value={filter}
                  onChange={(value) =>
                    setParams(value ? { campaign: value } : {})
                  }
                  options={[
                    { value: "", label: "全部比赛" },
                    ...(campaigns.data?.campaigns ?? []).map((c) => ({
                      value: c.id,
                      label: c.name || c.id,
                    })),
                  ]}
                />
              </ResourceState>
            )}
            <Refresh
              resource={{
                refreshing: standings.refreshing || history.refreshing,
                updated: standings.updated,
                refresh,
              }}
            />
          </CardAction>
        </CardHeader>
        <CardContent>
          <ResourceState resource={history}>
            <ScoreTrend series={series} />
          </ResourceState>
        </CardContent>
      </Card>
      {!contestant && !campaignContext && roster.error && (
        <p role="alert">队名加载失败，暂时显示计分标识。请刷新重试。</p>
      )}
      <Card>
        <CardHeader>
          <CardTitle>队伍成绩</CardTitle>
          <CardDescription>
            {filter
              ? "仅展示当前比赛队伍；名次沿用计分服务的全局排名。"
              : "所有比赛队伍的全局排名。"}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <ResourceState resource={standings}>
            {filtered.length === 0 ? (
              <Blank title="暂无计分数据" />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>全局名次</TableHead>
                    <TableHead>队伍</TableHead>
                    {!filter && <TableHead>比赛</TableHead>}
                    <TableHead className="text-right">得分</TableHead>
                    <TableHead>成员</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filtered.map((s, index) => (
                    <TableRow key={`${s.campaign_id}:${s.name}:${index}`}>
                      <TableCell className="tabular-nums">{s.pos}</TableCell>
                      <TableCell>{displayName(s.name)}</TableCell>
                      {!filter && (
                        <TableCell>{s.campaign_id || "未关联比赛"}</TableCell>
                      )}
                      <TableCell className="text-right font-medium tabular-nums">
                        {s.score}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {s.members
                          .map((m) => `${m.name}（${m.score}）`)
                          .join("、") || "无成员信息"}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </ResourceState>
        </CardContent>
      </Card>
    </div>
  );
}
