import { BScoreView } from "./bscore";
import { useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import type { CampaignList, ScoreboardSnapshot } from "../../types";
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
  const query =
    !contestant && filter ? `?campaign_id=${encodeURIComponent(filter)}` : "";
  const snapshot = useResource(
    `scoreboard-snapshot:${contestant ? "contestant" : "admin"}:${filter}`,
    () => client.get<ScoreboardSnapshot>(`${endpoint}/snapshot${query}`),
  );
  const campaignContext = useOptionalCampaign();
  const campaigns = useResource(
    `scoreboard-campaigns:${contestant ? "contestant" : "admin"}:${campaignContext?.campaign.id ?? "global"}`,
    () =>
      contestant || campaignContext
        ? Promise.resolve({ campaigns: [] } as CampaignList)
        : api.get<CampaignList>("/v1/campaigns"),
  );
  const filtered = (snapshot.data?.standings ?? []).filter(
    (s) => !filter || s.campaign_id === filter,
  );
  const series = (snapshot.data?.series ?? [])
    .filter((s) => !filter || s.campaign_id === filter)
    .map((s) => ({ ...s, name: s.team_name || s.name }));
  const refresh = () => {
    snapshot.refresh();
    campaigns.refresh();
  };

  return (
    <>
      {(filter || contestant) && (
        <BScoreView campaignId={filter} contestant={!!contestant} />
      )}
      <ResourceState resource={snapshot}>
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
                    refreshing: snapshot.refreshing,
                    updated: snapshot.updated,
                    refresh,
                  }}
                />
              </CardAction>
            </CardHeader>
            <CardContent>
              <ScoreTrend series={series} />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>A 榜 · Flag 成绩</CardTitle>
              <CardDescription>
                {filter
                  ? "本场比赛排名；同分时先达到该分数者优先，完全相同则并列。"
                  : "所有比赛队伍的全局排名。"}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {filtered.length === 0 ? (
                <Blank title="暂无计分数据" />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{filter ? "比赛名次" : "全局名次"}</TableHead>
                      <TableHead>队伍</TableHead>
                      {!filter && <TableHead>比赛</TableHead>}
                      <TableHead className="text-right">得分</TableHead>
                      <TableHead>成员</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((s, index) => (
                      <TableRow key={`${s.campaign_id}:${s.team_id ?? index}`}>
                        <TableCell className="tabular-nums">{s.pos}</TableCell>
                        <TableCell>{s.team_name || s.name}</TableCell>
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
            </CardContent>
          </Card>
        </div>
      </ResourceState>
    </>
  );
}
