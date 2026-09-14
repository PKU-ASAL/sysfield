import { useEffect, useState } from "react";
import { Eye, Layers, Medal, Star, type LucideIcon } from "lucide-react";
import { api, ApiError, withToken } from "../lib/api";
import type { ContestantMe, ContestantPackage, ContestantScore, ScenarioDetail, ScoreboardEntry, ScoreboardHistory, ScoreboardList, ScoreSeries, SlaResult } from "../types";
import { PHASE } from "../lib/format";
import { notify } from "../lib/notify";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Empty, EmptyHeader, EmptyTitle } from "../components/ui/empty";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Skeleton } from "../components/ui/skeleton";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { UptimeBar } from "../components/uptime-bar";
import { StatusDot } from "../components/status-dot";
import { ScoreTrend } from "../components/score-trend";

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
  const [me, setMe] = useState<ContestantMe | null>(null);
  const [score, setScore] = useState<ContestantScore | null>(null);
  const [sla, setSla] = useState<SlaResult | null>(null);
  const [standings, setStandings] = useState<ScoreboardEntry[]>([]);
  const [history, setHistory] = useState<ScoreSeries[]>([]);
  const [window, setWindow] = useState("1h");
  const [taskDetail, setTaskDetail] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      const c = withToken(token);
      try {
        const [m, s, sb, sh] = await Promise.all([
          c.get<ContestantMe>("/v1/contestant/me"),
          c.get<ContestantScore>("/v1/contestant/scores"),
          c.get<ScoreboardList>("/v1/contestant/scoreboard"),
          c.get<ScoreboardHistory>("/v1/contestant/scoreboard/history"),
        ]);
        setMe(m);
        setScore(s);
        setStandings(sb.standings || []);
        setHistory(sh.series || []);
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          onLogout();
          return;
        }
        notify(err instanceof Error ? err.message : String(err), "error");
      }
    })();
  }, [token]);

  useEffect(() => {
    const loadSla = async () => {
      try {
        setSla(await withToken(token).get<SlaResult>(`/v1/contestant/sla?window=${encodeURIComponent(window)}`));
      } catch (err) {
        notify(err instanceof Error ? err.message : String(err), "error");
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
      notify("已下载 wg0.conf（wireguard 配置）");
    } catch (err) {
      notify(`下载失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  async function viewTask(revisionId: string) {
    try {
      const d = await api.get<ScenarioDetail>(`/v1/scenarios/${encodeURIComponent(revisionId)}`);
      const tasks = [d.task_low, d.task_mid, d.task_high].filter(Boolean).join("\n\n");
      setTaskDetail(tasks ? `${d.description}\n\n${tasks}` : d.description || "该题暂无题面。");
    } catch (err) {
      notify(`加载题面失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  async function activate(assignmentId: string) {
    try {
      await withToken(token).post(`/v1/contestant/assignments/${encodeURIComponent(assignmentId)}/activate`);
      notify("已切换到该题");
      const m = await withToken(token).get<ContestantMe>("/v1/contestant/me");
      setMe(m);
    } catch (err) {
      notify(`切换失败: ${err instanceof Error ? err.message : String(err)}`, "error");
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
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-3">
        <h2 className="text-lg font-semibold">我的环境</h2>
        {me && (
          <Badge variant="info">
            {me.campaign_id} / {me.name}
          </Badge>
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <StatTile icon={Star} label="我的积分" value={score?.score ?? 0} loading={me === null} />
        <StatTile icon={Medal} label="名次" value={score?.pos ?? "—"} loading={me === null} />
        <StatTile icon={Layers} label="环境数" value={me?.assignments.length ?? 0} loading={me === null} />
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">计分榜</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <ScoreTrend series={history} />
          {standings.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>暂无计分数据</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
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
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">我的环境</CardTitle>
        </CardHeader>
        <CardContent>
          {(me?.assignments ?? []).length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>暂无环境</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>assignment_id</TableHead>
                  <TableHead>赛题</TableHead>
                  <TableHead>阶段</TableHead>
                  <TableHead>状态</TableHead>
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
                    <TableCell>
                      <Badge variant={a.active ? "ok" : "info"}>{a.active ? "活跃" : "休眠"}</Badge>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right">
                      {!a.active && (
                        <Button size="sm" onClick={() => activate(a.assignment_id)}>
                          切换到此题
                        </Button>
                      )}
                      <Button size="sm" variant="outline" className="ml-1" onClick={() => viewTask(a.scenario_revision_id)}>
                        <Eye data-icon="inline-start" />
                        题面
                      </Button>
                      {a.active && (
                        <Button size="sm" variant="outline" className="ml-1" onClick={() => download(a.assignment_id)}>
                          下载接入配置
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between gap-2">
          <CardTitle className="text-base">我的 SLA</CardTitle>
          <Select value={window} onValueChange={(v) => setWindow(v as string)}>
            <SelectTrigger className="w-28">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="1h">1 小时</SelectItem>
                <SelectItem value="6h">6 小时</SelectItem>
                <SelectItem value="24h">24 小时</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </CardHeader>
        <CardContent>
          <div className="mb-3 text-sm text-muted-foreground">
            {svcTotal} 服务 · <span className="text-ok">{svcUp} 正常</span> · <span className="text-bad">{svcDown} 异常</span>
          </div>
          {sla && sla.environments.length === 0 && (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>暂无 SLA 数据</EmptyTitle>
              </EmptyHeader>
            </Empty>
          )}
          <div className="flex flex-col gap-3">
            {(sla?.environments ?? []).map((env) => (
              <div key={env.topology} className="rounded-lg border p-3">
                <div className="mb-2 font-mono text-xs text-muted-foreground">{env.topology}</div>
                <div className="flex flex-col gap-2">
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
          </div>
        </CardContent>
      </Card>

      <Dialog open={taskDetail !== null} onOpenChange={(o) => !o && setTaskDetail(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>题面</DialogTitle>
          </DialogHeader>
          <pre className="whitespace-pre-wrap rounded-md bg-muted p-3 text-sm leading-relaxed text-muted-foreground">{taskDetail}</pre>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function StatTile({ icon: Icon, label, value, loading }: { icon: LucideIcon; label: string; value: number | string; loading?: boolean }) {
  return (
    <Card>
      <CardContent className="p-4">
        <div className="flex items-center gap-3">
          <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
            <Icon className="size-4" />
          </div>
          <div className="min-w-0">
            {loading ? <Skeleton className="h-8 w-16" /> : <div className="text-2xl leading-none font-bold tabular-nums">{value}</div>}
            <div className="mt-1.5 text-xs text-muted-foreground">{label}</div>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
