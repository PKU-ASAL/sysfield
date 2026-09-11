import { useEffect, useState } from "react";
import { adminApi as api } from "../lib/api";
import type { CampaignList, ScoreboardEntry, ScoreboardHistory, ScoreboardList, ScoreSeries } from "../lib/types";
import { useToast } from "../components/toast";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Select } from "../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { ScoreTrend } from "../components/score-trend";

export default function ScoreboardView() {
  const toast = useToast();
  const [campaigns, setCampaigns] = useState<CampaignList["campaigns"]>([]);
  const [filter, setFilter] = useState("");
  const [standings, setStandings] = useState<ScoreboardEntry[]>([]);
  const [history, setHistory] = useState<ScoreSeries[]>([]);

  async function loadCampaigns() {
    try {
      const data = await api.get<CampaignList>("/v1/campaigns");
      setCampaigns(data.campaigns || []);
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    }
  }

  async function load() {
    try {
      const [s, h] = await Promise.all([
        api.get<ScoreboardList>("/v1/scoreboard"),
        api.get<ScoreboardHistory>("/v1/scoreboard/history"),
      ]);
      setStandings(s.standings || []);
      setHistory(h.series || []);
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    }
  }

  useEffect(() => {
    loadCampaigns();
    load();
  }, []);

  const filteredStandings = standings.filter((s) => !filter || s.campaign_id === filter);
  const filteredHistory = history.filter((s) => !filter || s.campaign_id === filter);

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-row items-center justify-between space-y-0">
          <CardTitle>计分榜</CardTitle>
          <div className="flex items-center gap-2">
            <Select value={filter} onChange={(e) => setFilter(e.target.value)} className="w-48">
              <option value="">全部</option>
              {campaigns.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name || c.id}
                </option>
              ))}
            </Select>
            <Button size="sm" variant="outline" onClick={load}>
              刷新
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <ScoreTrend series={filteredHistory} />
        </CardContent>
      </Card>

      <Card>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名次</TableHead>
                <TableHead>队伍</TableHead>
                <TableHead>比赛</TableHead>
                <TableHead>得分</TableHead>
                <TableHead>成员</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredStandings.map((s) => (
                <TableRow key={s.pos}>
                  <TableCell className="tabular-nums">{s.pos}</TableCell>
                  <TableCell>{s.name}</TableCell>
                  <TableCell>{s.campaign_id || "—"}</TableCell>
                  <TableCell className="tabular-nums">{s.score}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {s.members.map((m) => `${m.name}（${m.score}）`).join("、")}
                  </TableCell>
                </TableRow>
              ))}
              {filteredStandings.length === 0 && (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                    暂无计分数据。
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  );
}
