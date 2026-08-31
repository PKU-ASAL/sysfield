import { useEffect, useRef, useState } from "react";
import { LogOut, RefreshCw, Upload } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiError } from "../api/client";
import type { ConsoleSession } from "../api/types";
import {
  addChallengeToCompetition, addTeamToCompetition, archiveCompetition, beginPreparation,
  createChallenge, createCompetition, createTeam, destroyCompetition, discardCompetition, endCompetition,
  freezeCompetition, getCompetition, getCurrentPreparation, getPreparation, listCompetitionAssignments, listCompetitions, listScenarios,
  openCompetition, publishBundle, readyCompetition, runPreflight, getRevisionTopology, rotateTeamToken,
  type Assignment, type Challenge, type Competition, type PreparationView, type ScenarioRevision, type RevisionTopology, type Team,
} from "../api/admin";
import { RoomConsole } from "./RoomConsole";

type LaunchRequest = { kind: "trial" | "competition"; scenarioID: string; revisionID: string };

export function AdminConsole({ session, onExit }: { session: ConsoleSession; onExit: () => void }) {
  const [view, setView] = useState<"scenarios" | "competitions" | "room">("scenarios");
  const [revisionID, setRevisionID] = useState("");
  const [roomAssignment, setRoomAssignment] = useState("");
  const [launch, setLaunch] = useState<LaunchRequest>();
  return (
    <main className="min-h-dvh flex flex-col">
      <header className="flex items-center justify-between px-6 h-16 border-b shrink-0">
        <div className="flex items-center gap-2.5 font-bold">
          <span className="grid place-items-center size-7 border border-primary text-primary rounded-md text-[11px] font-mono">CF</span>
          CyberField 管理台
        </div>
        <div className="flex items-baseline gap-3 text-sm text-muted-foreground">
          <strong className="text-foreground">管理员</strong><small>控制平面</small>
        </div>
        <Button variant="ghost" size="icon" onClick={onExit} title="退出"><LogOut /></Button>
      </header>

      <div className="px-6 py-3 border-b shrink-0">
        <Tabs value={view} onValueChange={(value) => setView(value as typeof view)}>
          <TabsList>
            <TabsTrigger value="scenarios">场景</TabsTrigger>
            <TabsTrigger value="competitions">比赛</TabsTrigger>
            <TabsTrigger value="room">房间</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      <div className="flex-1 overflow-y-auto p-6">
        {view === "scenarios"
          ? <ScenariosTab session={session} revisionID={revisionID} onPublished={setRevisionID} onLaunch={(kind, scenarioID, revisionID) => { setLaunch({ kind, scenarioID, revisionID }); setView("competitions"); }} />
          : view === "competitions"
            ? <CompetitionsTab session={session} revisionID={revisionID} launch={launch} onLaunchConsumed={() => setLaunch(undefined)} />
            : roomAssignment.trim()
              ? <RoomConsole session={{ ...session, assignmentID: roomAssignment.trim() }} onExit={() => setRoomAssignment("")} />
              : <RoomEntry value={roomAssignment} onChange={setRoomAssignment} />}
      </div>
    </main>
  );
}

function stateVariant(state: string): "default" | "secondary" | "destructive" | "outline" {
  if (state === "running") return "default";
  if (state === "failed") return "destructive";
  if (state === "archived" || state === "aborted") return "secondary";
  return "outline";
}

function RoomEntry({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <div className="grid gap-4 max-w-3xl">
      <Card>
        <CardHeader><CardTitle className="text-base">查看房间</CardTitle></CardHeader>
        <CardContent>
          <p className="text-muted-foreground text-sm mb-4">输入 assignment ID 查看对应房间的拓扑与观测引用。</p>
          <div className="grid gap-1.5">
            <Label>Assignment ID</Label>
            <Input value={value} onChange={(event) => onChange(event.target.value)} placeholder="assignment-xxx" />
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

function ScenariosTab({ session, revisionID, onPublished, onLaunch }: { session: ConsoleSession; revisionID: string; onPublished: (id: string) => void; onLaunch: (kind: "trial" | "competition", scenarioID: string, revisionID: string) => void }) {
  const [scenarios, setScenarios] = useState<ScenarioRevision[]>([]);
  const [scenarioID, setScenarioID] = useState("");
  const [file, setFile] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();
  const [preview, setPreview] = useState<RevisionTopology>();
  const [previewError, setPreviewError] = useState<string>();
  const [showPublish, setShowPublish] = useState(false);

  const loadPreview = async (id: string) => {
    setPreview(undefined); setPreviewError(undefined);
    try { setPreview(await getRevisionTopology(session, id)); }
    catch (reason) {
      if (reason instanceof ApiError && reason.status === 404) {
        setPreviewError("该场景无拓扑元数据（metadata/topology.yaml）");
      } else {
        setPreviewError(reason instanceof Error ? reason.message : "预览加载失败");
      }
    }
  };

  const load = async () => {
    try { setScenarios((await listScenarios(session)).scenarios); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  };
  useEffect(() => { void load(); }, [session]);

  const publish = async () => {
    if (!scenarioID.trim() || !file) return;
    setBusy(true); setMessage(undefined); setError(undefined);
    try {
      const revision = await publishBundle(session, scenarioID.trim(), file);
      onPublished(revision.id);
      setMessage(`已发布 revision ${revision.id}`);
      setFile(undefined); setScenarioID("");
      await load();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "发布失败");
    } finally { setBusy(false); }
  };

  return (
    <div className="grid gap-4 max-w-3xl">
      <Card>
        <CardHeader className="flex-row items-center gap-3 space-y-0">
          <CardTitle className="text-base flex-1">已发布场景</CardTitle>
          <Button variant="ghost" size="icon" onClick={load}><RefreshCw /></Button>
        </CardHeader>
        <CardContent>
          {scenarios.length === 0
            ? <p className="text-muted-foreground text-sm">还没有场景，先在下方发布一个 bundle。</p>
            : <Table>
              <TableHeader><TableRow>
                <TableHead>场景 ID</TableHead>
                <TableHead>最新 revision</TableHead>
                <TableHead>provider</TableHead>
                <TableHead>发布时间</TableHead>
                <TableHead>操作</TableHead>
              </TableRow></TableHeader>
              <TableBody>
                {scenarios.map((s) => (
                  <TableRow key={s.id} onClick={() => { onPublished(s.id); void loadPreview(s.id); }} className={`cursor-pointer ${s.id === revisionID ? "bg-muted/60" : ""}`}>
                    <TableCell className="font-medium">{s.scenario_id}{s.id === revisionID && " ✓"}</TableCell>
                    <TableCell className="font-mono text-xs">{s.id}</TableCell>
                    <TableCell>{s.provider}</TableCell>
                    <TableCell className="text-muted-foreground text-xs">{formatPublishedAt(s.created_at)}</TableCell>
                    <TableCell>
                      <div className="flex gap-1.5">
                        <Button variant="outline" size="sm" onClick={(e) => { e.stopPropagation(); onLaunch("trial", s.scenario_id, s.id); }}>试跑</Button>
                        <Button variant="default" size="sm" onClick={(e) => { e.stopPropagation(); onLaunch("competition", s.scenario_id, s.id); }}>部署</Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>}
        </CardContent>
      </Card>

      {(preview || previewError) && (
        <Card>
          <CardHeader><CardTitle className="text-base">拓扑预览</CardTitle></CardHeader>
          <CardContent>
            {previewError && <p className="text-destructive text-sm">{previewError}</p>}
            {preview && (
              <>
                <p className="text-muted-foreground text-sm mb-3">{preview.nodes.length} 节点 · {preview.links.length} 链路</p>
                <Table>
                  <TableHeader><TableRow>
                    <TableHead>节点</TableHead>
                    <TableHead>类型</TableHead>
                    <TableHead>区域</TableHead>
                  </TableRow></TableHeader>
                  <TableBody>
                    {preview.nodes.map((node) => (
                      <TableRow key={node.id}>
                        <TableCell className="font-medium">{node.label || node.id}</TableCell>
                        <TableCell className="font-mono text-xs">{node.kind}</TableCell>
                        <TableCell className="text-muted-foreground text-xs">{node.zone || "—"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </>
            )}
          </CardContent>
        </Card>
      )}

      {showPublish
        ? <Card>
          <CardHeader className="flex-row items-center gap-3 space-y-0">
            <CardTitle className="text-base flex-1">发布新场景</CardTitle>
            <Button variant="ghost" size="sm" onClick={() => setShowPublish(false)}>收起</Button>
          </CardHeader>
          <CardContent>
            <p className="text-muted-foreground text-sm mb-4">上传预构建的场景 bundle（.tar.gz）。bundle 内必须含 scenario.yaml，且 name 与场景 ID 一致。</p>
            <div className="grid gap-3">
              <div className="grid gap-1.5">
                <Label>场景 ID</Label>
                <Input value={scenarioID} onChange={(e) => setScenarioID(e.target.value)} placeholder="campaign-L3-easy" />
              </div>
              <div className="grid gap-1.5">
                <Label>Bundle 文件</Label>
                <Input type="file" accept=".tar.gz,.tgz,application/gzip" onChange={(e) => setFile(e.target.files?.[0])} />
              </div>
            </div>
            <Button className="mt-4" onClick={publish} disabled={busy || !scenarioID.trim() || !file}><Upload /> 发布</Button>
            {revisionID && <p className="text-muted-foreground text-sm mt-3">当前 revision：<code className="font-mono text-xs">{revisionID}</code></p>}
            {message && <p className="text-sm mt-3">{message}</p>}
            {error && <p className="text-sm mt-3 text-destructive">{error}</p>}
          </CardContent>
        </Card>
        : <Button variant="ghost" onClick={() => setShowPublish(true)}>+ 发布新场景</Button>}
    </div>
  );
}

function CompetitionsTab({ session, revisionID, launch, onLaunchConsumed }: { session: ConsoleSession; revisionID: string; launch?: LaunchRequest; onLaunchConsumed: () => void }) {
  const [competitions, setCompetitions] = useState<Competition[]>([]);
  const [selectedID, setSelectedID] = useState<string>();
  const [competition, setCompetition] = useState<Competition>();
  const [preparation, setPreparation] = useState<PreparationView>();
  const [newID, setNewID] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();
  const [assignments, setAssignments] = useState<Assignment[]>([]);
  // 轮换后新 token 只在弹窗显示一次；这里存一份以便展示，刷新即失但可再轮换。
  const [rotatedTokens, setRotatedTokens] = useState<Record<string, string>>({});

  const loadAssignments = async () => {
    if (!competition) return;
    try { setAssignments((await listCompetitionAssignments(session, competition.id)).assignments); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "加载 assignment 失败"); }
  };

  const rotateToken = async (teamID: string) => {
    try {
      const result = await rotateTeamToken(session, teamID);
      setRotatedTokens((previous) => ({ ...previous, [teamID]: result.access_token }));
      setMessage(`已为 ${teamID} 轮换 token（旧 token 立即失效）`);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "轮换失败");
    }
  };

  const load = async () => {
    try { setCompetitions((await listCompetitions(session)).competitions); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  };
  useEffect(() => { void load(); }, [session]);

  const select = async (id: string) => {
    setSelectedID(id); setMessage(undefined); setError(undefined); setPreparation(undefined);
    try {
      const c = await getCompetition(session, id);
      setCompetition(c);
      if (c.state === "preparing") {
        const prep = await getCurrentPreparation(session, id);
        setPreparation(await getPreparation(session, id, prep.id));
      }
    } catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  };

  const run = async (fn: () => Promise<unknown>, ok: string, opts?: { reselect?: boolean }) => {
    setBusy(true); setMessage(undefined); setError(undefined);
    try { await fn(); setMessage(ok); if (opts?.reselect !== false && competition) await select(competition.id); await load(); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "操作失败"); }
    finally { setBusy(false); }
  };

  const discard = (id: string, version: number) => run(async () => {
    await discardCompetition(session, id, version);
    if (competition?.id === id) { setCompetition(undefined); setSelectedID(undefined); setPreparation(undefined); }
  }, "已废弃", { reselect: false });

  const preflightAndPrepare = async (id: string, c: Competition) => {
    setMessage("preflight 校验…");
    let report = await runPreflight(session, id, c.version);
    // 基础设施评估循环周期是 1 分钟，freeze 后要等它写证据才能通过
    // provider.evidence / agent.capabilities / challenge 检查。轮询最长 3 分钟。
    for (let i = 0; i < 360 && !report.checks.every((check) => check.state === "passed"); i++) {
      await new Promise((resolve) => setTimeout(resolve, 500));
      report = await runPreflight(session, id, c.version);
    }
    const failed = report.checks.filter((check) => check.state !== "passed");
    if (failed.length > 0) throw new Error("preflight 未通过：" + failed.map((check) => check.name).join("、"));
    setMessage("开始准备沙箱…");
    const prep = await beginPreparation(session, id, c.version, report.id);
    setPreparation(await getPreparation(session, id, prep.id));
    setCompetition(await getCompetition(session, id));
  };

  const resume = async (c: Competition) => {
    await preflightAndPrepare(c.id, c);
  };

  const buildAndPrepare = async (
    id: string,
    kind: "competition" | "trial",
    teams: { id: string; name: string }[],
    challenges: { id: string; name: string }[],
    revisionID: string,
  ) => {
    await createCompetition(session, id, id, kind);
    const createdTeams: Team[] = [];
    for (const team of teams) createdTeams.push(await createTeam(session, team.id, team.name));
    const createdChallenges: Challenge[] = [];
    for (const challenge of challenges) createdChallenges.push(await createChallenge(session, challenge.id, challenge.name, revisionID));
    let c = await getCompetition(session, id);
    for (const team of createdTeams) await addTeamToCompetition(session, id, team.id, c.version);
    for (const challenge of createdChallenges) await addChallengeToCompetition(session, id, challenge.id, c.version);
    setMessage("冻结比赛…");
    c = await freezeCompetition(session, id, c.version);
    await preflightAndPrepare(id, c);
  };

  const initialize = () => run(async () => {
    const id = newID.trim();
    setMessage("创建比赛…");
    await buildAndPrepare(id, "competition",
      [{ id: `${id}-team-a`, name: `${id}-team-a` }, { id: `${id}-team-b`, name: `${id}-team-b` }],
      [{ id: `${id}-small`, name: `${id}-small` }, { id: `${id}-mixed`, name: `${id}-mixed` }],
      revisionID.trim());
    setNewID("");
  }, "已初始化并开始准备");

  const runTrial = (scenarioID: string, revisionID: string) => run(async () => {
    const id = `trial-${scenarioID}-${Date.now()}`;
    setMessage("创建试跑比赛…");
    await buildAndPrepare(id, "trial",
      [{ id: `${id}-team`, name: `${id}-team` }],
      [{ id: `${id}-challenge`, name: `${id}-challenge` }],
      revisionID);
  }, "试跑已开始准备");

  const runDeploy = (scenarioID: string, revisionID: string) => run(async () => {
    const id = `comp-${scenarioID}-${Date.now()}`;
    setMessage("创建比赛…");
    await buildAndPrepare(id, "competition",
      [{ id: `${id}-team-a`, name: `${id}-team-a` }, { id: `${id}-team-b`, name: `${id}-team-b` }],
      [{ id: `${id}-small`, name: `${id}-small` }, { id: `${id}-mixed`, name: `${id}-mixed` }],
      revisionID);
  }, "比赛已创建并开始准备");

  const consumedLaunch = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!launch) { consumedLaunch.current = undefined; return; }
    const key = `${launch.kind}:${launch.scenarioID}:${launch.revisionID}`;
    if (consumedLaunch.current === key) return;
    consumedLaunch.current = key;
    onLaunchConsumed();
    if (launch.kind === "trial") void runTrial(launch.scenarioID, launch.revisionID);
    else void runDeploy(launch.scenarioID, launch.revisionID);
  }, [launch]);

  const drive = (action: (c: Competition) => Promise<unknown>, ok: string) => run(async () => {
    if (!competition) return;
    await action(competition);
  }, ok);

  const items = preparation?.items ?? [];
  const readyItems = items.filter((item) => item.stage === "ready").length;
  const failedItems = items.filter((item) => item.stage === "failed").length;
  const allReady = items.length > 0 && readyItems === items.length;

  useEffect(() => {
    if (!competition || competition.state !== "preparing" || !preparation || allReady) return;
    const timer = setInterval(() => {
      getPreparation(session, competition.id, preparation.preparation.id)
        .then(setPreparation).catch(() => {});
    }, 2000);
    return () => clearInterval(timer);
  }, [competition?.state, preparation?.preparation.id, allReady, session]);

  // 比赛进入 ready/running 后，assignment 才由状态转换批量创建——此时自动加载凭证。
  useEffect(() => {
    if (!competition || (competition.state !== "ready" && competition.state !== "running")) return;
    void loadAssignments();
  }, [competition?.state]);

  const state = competition?.state;

  const visibleCompetitions = competitions.filter((c) => c.state !== "discarded");

  return (
    <div className="grid gap-4 max-w-3xl">
      <Card>
        <CardHeader className="flex-row items-center gap-3 space-y-0">
          <CardTitle className="text-base flex-1">比赛</CardTitle>
          <Button variant="ghost" size="icon" onClick={load}><RefreshCw /></Button>
        </CardHeader>
        <CardContent>
          {visibleCompetitions.length === 0
            ? <p className="text-muted-foreground text-sm">还没有比赛。先在「场景」发布一个场景，再在下方初始化比赛。</p>
            : <Table>
              <TableHeader><TableRow>
                <TableHead>ID</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>version</TableHead>
              </TableRow></TableHeader>
              <TableBody>
                {visibleCompetitions.map((c) => (
                  <TableRow key={c.id} onClick={() => select(c.id)} className={`cursor-pointer ${c.id === selectedID ? "bg-muted/60" : ""}`}>
                    <TableCell className="font-medium">{c.id}</TableCell>
                    <TableCell>
                      <Badge variant={stateVariant(c.state)}>{c.state}</Badge>{" "}{c.kind === "trial" && <Badge variant="secondary">试跑</Badge>}
                      {(c.state === "draft" || c.state === "frozen") && (
                        <Button variant="ghost" size="sm" className="ml-2" onClick={(e) => { e.stopPropagation(); void discard(c.id, c.version); }} disabled={busy}>废弃</Button>
                      )}
                    </TableCell>
                    <TableCell>{c.version}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader><CardTitle className="text-base">初始化比赛</CardTitle></CardHeader>
        <CardContent>
          <p className="text-muted-foreground text-sm mb-4">输入比赛 ID，自动建 2 队 2 题并 freeze + prepare。</p>
          <div className="grid gap-3">
            <div className="grid gap-1.5">
              <Label>场景 revision</Label>
              <Input value={revisionID} readOnly placeholder="先在「场景」点选一条记录" />
            </div>
            <div className="grid gap-1.5">
              <Label>比赛 ID</Label>
              <Input value={newID} onChange={(e) => setNewID(e.target.value)} placeholder="pilot-xxx" />
            </div>
          </div>
          <Button className="mt-4" onClick={initialize} disabled={busy || !newID.trim() || !revisionID}>初始化</Button>
        </CardContent>
      </Card>

      {competition && (
        <Card>
          <CardHeader className="flex-row items-center gap-3 space-y-0">
            <CardTitle className="text-base">比赛详情</CardTitle>
            <Badge variant={stateVariant(state ?? "")}>{state}</Badge>
            <span className="text-muted-foreground text-sm">version {competition.version}</span>
          </CardHeader>
          <CardContent>
            {items.length > 0 && (
              <p className="text-muted-foreground text-sm mb-3">
                准备 {readyItems}/{items.length} 就绪{allReady ? " ✓" : ""}{failedItems > 0 ? `，${failedItems} 失败` : ""}
              </p>
            )}
            <div className="flex gap-2 flex-wrap mb-4">
              {state === "preparing" && allReady && <Button onClick={() => drive((c) => readyCompetition(session, c.id, c.version, preparation!.preparation.id), "已 ready")} disabled={busy}>ready</Button>}
              {state === "ready" && <Button onClick={() => drive((c) => openCompetition(session, c.id, c.version), "已 open")} disabled={busy}>open</Button>}
              {state === "running" && <Button onClick={() => drive((c) => endCompetition(session, c.id, c.version), "已 end")} disabled={busy}>end</Button>}
              {state === "ended" && <Button onClick={() => drive((c) => destroyCompetition(session, c.id, c.version), "已 destroy")} disabled={busy}>destroy</Button>}
              {(state === "ended" || state === "aborted") && <Button onClick={() => drive((c) => archiveCompetition(session, c.id, c.version), "已 archive")} disabled={busy}>archive</Button>}
              {state === "frozen" && <Button onClick={() => drive(resume, "已继续准备")} disabled={busy}>继续</Button>}
              {(state === "draft" || state === "frozen") && <Button variant="destructive" onClick={() => void discard(competition.id, competition.version)} disabled={busy}>废弃</Button>}
            </div>
            {items.length > 0 && (
              <Table>
                <TableHeader><TableRow>
                  <TableHead>队伍</TableHead>
                  <TableHead>题目</TableHead>
                  <TableHead>阶段</TableHead>
                  <TableHead>attempt</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                  {items.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell>{item.team_id}</TableCell>
                      <TableCell>{item.challenge_id}</TableCell>
                      <TableCell>
                        <Badge variant={item.stage === "ready" ? "default" : item.stage === "failed" ? "destructive" : "outline"}>{item.stage}</Badge>
                        {item.failure_message && <span className="text-destructive text-xs ml-2">{item.failure_message}</span>}
                      </TableCell>
                      <TableCell>{item.attempt}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      )}

      {competition && (state === "ready" || state === "running") && (
        <Card>
          <CardHeader className="flex-row items-center gap-3 space-y-0">
            <CardTitle className="text-base flex-1">选手凭证</CardTitle>
            <Button variant="ghost" size="icon" onClick={loadAssignments} title="加载 assignment"><RefreshCw /></Button>
          </CardHeader>
          <CardContent>
            <p className="text-muted-foreground text-sm mb-4">
              选手用「API 地址 + 访问令牌 + Assignment ID」登录。点「轮换」生成新 token
              （旧 token 立即失效），复制后分发；丢失了随时可再轮换。
            </p>
            {assignments.length === 0
              ? <p className="text-muted-foreground text-sm">点右上角刷新加载 assignment（比赛 ready 后才会生成）。</p>
              : <Table>
                <TableHeader><TableRow>
                  <TableHead>队伍</TableHead>
                  <TableHead>题目 → Assignment ID</TableHead>
                  <TableHead>访问令牌</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                  {/* token 是队伍级的：按 team_id 去重，一队一行，题目列汇总该队所有 assignment。 */}
                  {[...new Map(assignments.map((a) => [a.team_id, a])).values()].map((row) => {
                    const teamAssignments = assignments.filter((a) => a.team_id === row.team_id);
                    return (
                      <TableRow key={row.team_id}>
                        <TableCell className="font-medium">{row.team_id}</TableCell>
                        <TableCell className="font-mono text-xs">
                          {teamAssignments.map((a) => (
                            <div key={a.id} className="break-all py-0.5">{a.challenge_id} → {a.id}</div>
                          ))}
                        </TableCell>
                        <TableCell className="font-mono text-xs">
                          {rotatedTokens[row.team_id]
                            ? <span className="break-all">{rotatedTokens[row.team_id]}</span>
                            : <Button variant="outline" size="sm" onClick={() => void rotateToken(row.team_id)}>轮换</Button>}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>}
          </CardContent>
        </Card>
      )}

      {message && <p className="text-sm">{message}</p>}
      {error && <p className="text-sm text-destructive">{error}</p>}
    </div>
  );
}

function formatPublishedAt(value?: string) {
  if (!value) return "—";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return "—";
  return new Intl.DateTimeFormat("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(parsed);
}
