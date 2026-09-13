import { useEffect, useState } from "react";
import { ApiError, withToken } from "../lib/api";
import type { ContestantMe, ContestantPackage, ContestantScore, ScoreboardEntry, ScoreboardList, SlaResult } from "../types";
import { PHASE } from "../lib/format";
import { useToast } from "../components/toast";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Select } from "../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { UptimeBar } from "../components/uptime-bar";
import { StatusDot } from "../components/status-dot";

function downloadFile(name: string, content: string) {
  const blob = new Blob([content], { type: "text/plain" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

export default function ContestantView({ token, onLogout }: { token: string; onLogout: () => void }) {
  const toast = useToast();
  const [me, setMe] = useState<ContestantMe | null>(null);
  const [score, setScore] = useState<ContestantScore | null>(null);
  const [sla, setSla] = useState<SlaResult | null>(null);
  const [standings, setStandings] = useState<ScoreboardEntry[]>([]);
  const [window, setWindow] = useState("1h");

  useEffect(() => {
    (async () => {
      const c = withToken(token);
      try {
        const [m, s, sb] = await Promise.all([
          c.get<ContestantMe>("/v1/contestant/me"),
          c.get<ContestantScore>("/v1/contestant/scores"),
          c.get<ScoreboardList>("/v1/contestant/scoreboard"),
        ]);
        setMe(m);
        setScore(s);
        setStandings(sb.standings || []);
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          onLogout();
          return;
        }
        toast(err instanceof Error ? err.message : String(err), "error");
      }
    })();
  }, [token]);

  useEffect(() => {
    const loadSla = async () => {
      try {
        setSla(await withToken(token).get<SlaResult>(`/v1/contestant/sla?window=${encodeURIComponent(window)}`));
      } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
      }
    };
    loadSla();
    const t = setInterval(loadSla, 30000);
    return () => clearInterval(t);
  }, [token, window]);

  async function download(assignmentId: string) {
    try {
      const pkg = await withToken(token).post<ContestantPackage>(
        `/v1/contestant/assignments/${encodeURIComponent(assignmentId)}/package`,
      );
      downloadFile("wg0.conf", pkg.wireguard_config);
      toast("已下载 wg0.conf（wireguard 配置）");
      if (pkg.task) toast(`题面：${pkg.task}`);
    } catch (err) {
      toast(`下载失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  let svcTotal = 0;
  let svcUp = 0;
  let svcDown = 0;
  for (const env of sla?.environments ?? []) {
    for (const s of env.services) {
      svcTotal++;
      if (s.segments.length === 0) continue;
      if (s.segments[s.segments.length - 1].up) svcUp++;
      else svcDown++;
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3">
        <h2 className="text-lg font-semibold">我的环境</h2>
        {me && (
          <Badge variant="info">
            {me.campaign_id} / {me.name}
          </Badge>
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <Card>
          <CardContent className="p-4">
            <div className="text-2xl font-bold tabular-nums">{score?.score ?? 0}</div>
            <div className="mt-1 text-xs text-muted-foreground">我的积分</div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-4">
            <div className="text-2xl font-bold tabular-nums">{score?.pos ?? "—"}</div>
            <div className="mt-1 text-xs text-muted-foreground">名次</div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-4">
            <div className="text-2xl font-bold tabular-nums">{me?.assignments.length ?? 0}</div>
            <div className="mt-1 text-xs text-muted-foreground">环境数</div>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">计分榜</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名次</TableHead>
                <TableHead>队伍</TableHead>
                <TableHead className="text-right">得分</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {standings.map((s) => (
                <TableRow key={s.pos}>
                  <TableCell className="tabular-nums">{s.pos}</TableCell>
                  <TableCell>{s.name.replace(/^\[.*?\]\s*/, "")}</TableCell>
                  <TableCell className="text-right tabular-nums">{s.score}</TableCell>
                </TableRow>
              ))}
              {standings.length === 0 && (
                <TableRow>
                  <TableCell colSpan={3} className="py-8 text-center text-muted-foreground">
                    暂无计分数据。
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">我的环境</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>assignment_id</TableHead>
                <TableHead>赛题</TableHead>
                <TableHead>阶段</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {(me?.assignments ?? []).map((a) => (
                <TableRow key={a.assignment_id}>
                  <TableCell className="font-mono text-xs text-muted-foreground">{a.assignment_id}</TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">{a.scenario_revision_id}</TableCell>
                  <TableCell>
                    <Badge variant={PHASE[a.phase].variant}>{PHASE[a.phase].label}</Badge>
                  </TableCell>
                  <TableCell className="text-right">
                    <Button size="sm" onClick={() => download(a.assignment_id)}>
                      下载接入包
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
              {(me?.assignments ?? []).length === 0 && (
                <TableRow>
                  <TableCell colSpan={4} className="py-8 text-center text-muted-foreground">
                    暂无环境
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between space-y-0">
          <CardTitle className="text-base">我的 SLA</CardTitle>
          <Select value={window} onChange={(e) => setWindow(e.target.value)} className="w-28">
            <option value="1h">1 小时</option>
            <option value="6h">6 小时</option>
            <option value="24h">24 小时</option>
          </Select>
        </CardHeader>
        <CardContent>
          <div className="mb-3 text-sm text-muted-foreground">
            {svcTotal} 服务 · <span className="text-ok">{svcUp} 正常</span> · <span className="text-bad">{svcDown} 异常</span>
          </div>
          <div className="space-y-3">
            {(sla?.environments ?? []).map((env) => (
              <div key={env.topology} className="rounded-lg border p-3">
                <div className="mb-2 font-mono text-xs text-muted-foreground">{env.topology}</div>
                <div className="space-y-2">
                  {env.services.map((s) => {
                    const lastUp = s.segments.length ? s.segments[s.segments.length - 1].up : null;
                    const status = lastUp == null ? "unknown" : lastUp ? "up" : "down";
                    const pct = s.segments.length === 0 ? null : (s.uptime * 100).toFixed(1);
                    return (
                      <div key={s.service} className="grid grid-cols-[160px_1fr_56px] items-center gap-3">
                        <div className="flex min-w-0 items-center gap-2">
                          <StatusDot status={status} />
                          <span className="truncate text-sm font-medium">{s.service}</span>
                        </div>
                        <UptimeBar segments={s.segments} />
                        <div className="text-right text-sm font-semibold tabular-nums">{pct == null ? "—" : `${pct}%`}</div>
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
            {sla && sla.environments.length === 0 && (
              <div className="py-8 text-center text-muted-foreground">暂无 SLA 数据。</div>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
