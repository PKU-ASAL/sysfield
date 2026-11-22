import { Tabs } from "@base-ui/react/tabs";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { overviewQuery } from "./overview-query";
import { BScoreView } from "./bscore";
import { useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import type { CampaignList, ScoreboardSnapshot } from "../../types";
import {
  Card,
  CardContent,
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
import {
  Blank,
  Choice,
  LinkButton,
  Refresh,
  ResourceState,
} from "../../components/page";
import { useOptionalCampaign } from "../campaigns/context";
import { useResource } from "../../hooks/use-resource";

export default function ScoreboardView({
  campaignId,
  contestant,
  trendFirst = false,
}: {
  campaignId?: string;
  contestant?: boolean;
  trendFirst?: boolean;
}) {
  const [params, setParams] = useSearchParams();
  const filter = campaignId ?? params.get("campaign") ?? "";
  const campaignContext = useOptionalCampaign();
  const campaigns = useResource(
    `scoreboard-campaigns:${contestant ? "contestant" : "admin"}:${campaignContext?.campaign.id ?? "global"}`,
    () =>
      contestant || campaignContext
        ? Promise.resolve({ campaigns: [] } as CampaignList)
        : api.get<CampaignList>("/v1/campaigns"),
  );
  return (
    <div className="flex min-w-0 flex-col gap-4">
      {!campaignId && !contestant && (
        <ResourceState resource={campaigns}>
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-sm font-medium">比赛</span>
            <Choice
              label="筛选比赛"
              value={filter}
              onChange={(value) =>
                setParams((previous) => {
                  const next = new URLSearchParams(previous);
                  if (value) next.set("campaign", value);
                  else next.delete("campaign");
                  return next;
                })
              }
              options={[
                { value: "", label: "全部比赛" },
                ...(campaigns.data?.campaigns ?? []).map((c) => ({
                  value: c.id,
                  label: c.name || c.id,
                })),
              ]}
            />
          </div>
        </ResourceState>
      )}
      <Tabs.Root
        key={`${!!contestant}:${filter}`}
        defaultValue="a"
        {...(trendFirst && {
          value: params.get("board") === "b" ? "b" : "a",
          onValueChange: (value: string) =>
            setParams(overviewQuery(params, { board: value })),
        })}
      >
        <Tabs.List aria-label="成绩榜单" className="flex gap-1 border-b pb-2">
          <Tabs.Tab
            value="a"
            className="rounded-md px-4 py-2 text-sm font-medium outline-ring focus-visible:outline-2 data-active:bg-accent"
          >
            A 榜
          </Tabs.Tab>
          <Tabs.Tab
            value="b"
            className="rounded-md px-4 py-2 text-sm font-medium outline-ring focus-visible:outline-2 data-active:bg-accent"
          >
            B 榜
          </Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="a" className="pt-4">
          <AScoreContent
            filter={filter}
            contestant={!!contestant}
            trendFirst={trendFirst}
          />
        </Tabs.Panel>
        <Tabs.Panel value="b" className="pt-4">
          {filter || contestant ? (
            <BScoreView campaignId={filter} contestant={!!contestant} />
          ) : (
            <Blank
              title="请选择一场比赛"
              description="B 榜按比赛查看，请先在上方选择比赛。"
            />
          )}
        </Tabs.Panel>
      </Tabs.Root>
    </div>
  );
}

function AScoreContent({
  filter,
  contestant,
  trendFirst,
}: {
  filter: string;
  contestant: boolean;
  trendFirst: boolean;
}) {
  const endpoint = contestant ? "/v1/contestant/scoreboard" : "/v1/scoreboard";
  const [params, setParams] = useSearchParams();
  const search = trendFirst ? (params.get("q") ?? "") : "";
  const needle = search.trim().toLocaleLowerCase();
  const query =
    !contestant && filter ? `?campaign_id=${encodeURIComponent(filter)}` : "";
  const snapshot = useResource(
    `scoreboard-snapshot:${contestant ? "contestant" : "admin"}:${filter}`,
    () => api.get<ScoreboardSnapshot>(`${endpoint}/snapshot${query}`),
  );
  const filtered = (snapshot.data?.standings ?? []).filter(
    (s) => !filter || s.campaign_id === filter,
  );
  const series = (snapshot.data?.series ?? [])
    .filter((s) => !filter || s.campaign_id === filter)
    .map((s) => ({ ...s, name: s.team_name || s.name }));
  const selected =
    trendFirst && filtered.find((team) => team.team_id === params.get("team"));
  const visible = filtered.filter(
    (team) =>
      !needle ||
      [team.team_name || team.name, team.team_id].some((value) =>
        value?.toLocaleLowerCase().includes(needle),
      ),
  );
  const trendCard = (
    <Card>
      <CardHeader className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <CardTitle>得分趋势</CardTitle>
          <CardDescription>
            队伍累计得分，悬停或使用方向键查看。
          </CardDescription>
        </div>
      </CardHeader>
      <CardContent>
        <ScoreTrend
          series={series}
          selectedTeam={selected ? selected.team_id : undefined}
        />
      </CardContent>
    </Card>
  );
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">
          {snapshot.error && snapshot.data
            ? "更新失败，当前显示上次成功数据"
            : "A 榜成绩与趋势来自同一快照"}
        </p>
        <Refresh resource={snapshot} />
      </div>
      <ResourceState resource={snapshot}>
        <div className="flex min-w-0 flex-col gap-4">
          {trendFirst && trendCard}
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
              {trendFirst && (
                <div className="mb-3 flex flex-wrap items-center gap-3">
                  <Input
                    type="search"
                    aria-label="筛选排名队伍"
                    placeholder="按队名或队伍 ID 筛选"
                    className="max-w-64"
                    value={search}
                    onChange={(event) =>
                      setParams(
                        overviewQuery(params, { q: event.target.value }),
                        { replace: true, preventScrollReset: true },
                      )
                    }
                  />
                  {selected && (
                    <>
                      <span className="text-sm">
                        已选 {selected.team_name || selected.name}（
                        {selected.team_id}）
                      </span>
                      {!series.some(
                        (team) =>
                          team.team_id === selected.team_id &&
                          team.points.length > 0,
                      ) && <span role="status">该队暂无得分记录</span>}
                      <LinkButton
                        variant="outline"
                        to={`?${overviewQuery(params, { view: "progress" })}`}
                      >
                        查看该队进度
                      </LinkButton>
                      <Button
                        variant="ghost"
                        onClick={() =>
                          setParams(overviewQuery(params, { team: "" }))
                        }
                      >
                        清除选择
                      </Button>
                    </>
                  )}
                </div>
              )}
              {visible.length === 0 ? (
                <Blank
                  title={
                    filtered.length ? "暂无符合条件的队伍" : "暂无计分数据"
                  }
                />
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
                    {visible.map((s, index) => (
                      <TableRow key={`${s.campaign_id}:${s.team_id ?? index}`}>
                        <TableCell className="tabular-nums">{s.pos}</TableCell>
                        <TableCell>
                          {trendFirst ? (
                            <Button
                              variant="ghost"
                              aria-pressed={
                                !!selected && selected.team_id === s.team_id
                              }
                              onClick={() =>
                                setParams(
                                  overviewQuery(params, { team: s.team_id }),
                                  { preventScrollReset: true },
                                )
                              }
                            >
                              {s.team_name || s.name}
                              <span className="text-xs text-muted-foreground">
                                {s.team_id}
                              </span>
                            </Button>
                          ) : (
                            s.team_name || s.name
                          )}
                        </TableCell>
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
          {!trendFirst && trendCard}
        </div>
      </ResourceState>
    </div>
  );
}
