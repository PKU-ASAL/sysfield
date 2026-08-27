import { useEffect, useState } from "react";
import { Badge, Button, Card, SegmentedControl, Table, TextField } from "@radix-ui/themes";
import { ArrowClockwise, SignOut, UploadSimple } from "@phosphor-icons/react";
import type { ConsoleSession } from "../api/types";
import {
  addChallengeToCompetition, addTeamToCompetition, archiveCompetition, beginPreparation,
  createChallenge, createCompetition, createTeam, destroyCompetition, endCompetition,
  freezeCompetition, getCompetition, getPreparation, listCompetitions, listScenarios,
  openCompetition, publishBundle, readyCompetition, runPreflight,
  type Competition, type PreparationView, type ScenarioRevision,
} from "../api/admin";

export function AdminConsole({ session, onExit }: { session: ConsoleSession; onExit: () => void }) {
  const [view, setView] = useState<"scenarios" | "competitions">("scenarios");
  const [revisionID, setRevisionID] = useState("");
  return <main className="admin-shell">
    <header className="topbar">
      <div className="brand"><span>CF</span> CyberField 管理台</div>
      <div className="room-identity"><strong>管理员</strong><small>控制平面</small></div>
      <div className="top-actions"><Button variant="ghost" onClick={onExit} title="退出"><SignOut /></Button></div>
    </header>
    <div className="admin-nav">
      <SegmentedControl.Root value={view} onValueChange={(value) => setView(value as typeof view)}>
        <SegmentedControl.Item value="scenarios">场景</SegmentedControl.Item>
        <SegmentedControl.Item value="competitions">比赛</SegmentedControl.Item>
      </SegmentedControl.Root>
    </div>
    <div className="admin-content">
      {view === "scenarios"
        ? <ScenariosTab session={session} revisionID={revisionID} onPublished={setRevisionID} />
        : <CompetitionsTab session={session} revisionID={revisionID} />}
    </div>
  </main>;
}

function stateColor(state: string) {
  if (state === "running") return "green" as const;
  if (state === "archived" || state === "aborted") return "gray" as const;
  if (state === "failed") return "red" as const;
  return "amber" as const;
}

function ScenariosTab({ session, revisionID, onPublished }: { session: ConsoleSession; revisionID: string; onPublished: (id: string) => void }) {
  const [scenarios, setScenarios] = useState<ScenarioRevision[]>([]);
  const [scenarioID, setScenarioID] = useState("");
  const [file, setFile] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();

  const load = async () => {
    try { setScenarios((await listScenarios(session)).scenarios); }
    catch { /* ignore */ }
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

  return <div className="admin-stack">
    <Card>
      <div className="card-head"><h3>已发布场景</h3><Button variant="ghost" onClick={load}><ArrowClockwise /></Button></div>
      {scenarios.length === 0
        ? <p className="muted">还没有场景，先在下方发布一个 bundle。</p>
        : <Table.Root size="1">
          <Table.Header><Table.Row>
            <Table.ColumnHeaderCell>场景 ID</Table.ColumnHeaderCell>
            <Table.ColumnHeaderCell>最新 revision</Table.ColumnHeaderCell>
            <Table.ColumnHeaderCell>provider</Table.ColumnHeaderCell>
          </Table.Row></Table.Header>
          <Table.Body>
            {scenarios.map((s) => <Table.Row key={s.id} onClick={() => onPublished(s.id)} style={{ cursor: "pointer", background: s.id === revisionID ? "var(--panel-2)" : undefined }}>
              <Table.Cell><strong>{s.scenario_id}</strong>{s.id === revisionID && " ✓"}</Table.Cell>
              <Table.Cell><code>{s.id}</code></Table.Cell>
              <Table.Cell>{s.provider}</Table.Cell>
            </Table.Row>)}
          </Table.Body>
        </Table.Root>}
    </Card>

    <Card>
      <div className="card-head"><h3>发布新场景</h3></div>
      <p className="muted">上传预构建的场景 bundle（.tar.gz）。bundle 内必须含 scenario.yaml，且 name 与场景 ID 一致。</p>
      <div className="form-grid">
        <label>场景 ID<TextField.Root value={scenarioID} onChange={(e) => setScenarioID(e.target.value)} placeholder="campaign-L3-easy" /></label>
        <label>Bundle 文件<input type="file" accept=".tar.gz,.tgz,application/gzip" onChange={(e) => setFile(e.target.files?.[0])} /></label>
      </div>
      <Button onClick={publish} disabled={busy || !scenarioID.trim() || !file}><UploadSimple /> 发布</Button>
      {revisionID && <p className="muted">当前 revision：<code>{revisionID}</code></p>}
      {message && <p className="action-message">{message}</p>}
      {error && <p className="action-message error">{error}</p>}
    </Card>
  </div>;
}

function CompetitionsTab({ session, revisionID }: { session: ConsoleSession; revisionID: string }) {
  const [competitions, setCompetitions] = useState<Competition[]>([]);
  const [selectedID, setSelectedID] = useState<string>();
  const [competition, setCompetition] = useState<Competition>();
  const [preparation, setPreparation] = useState<PreparationView>();
  const [newID, setNewID] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();

  const load = async () => {
    try { setCompetitions((await listCompetitions(session)).competitions); }
    catch { /* ignore */ }
  };
  useEffect(() => { void load(); }, [session]);

  const select = async (id: string) => {
    setSelectedID(id); setMessage(undefined); setError(undefined); setPreparation(undefined);
    try { setCompetition(await getCompetition(session, id)); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  };

  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setBusy(true); setMessage(undefined); setError(undefined);
    try { await fn(); setMessage(ok); if (competition) await select(competition.id); await load(); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "操作失败"); }
    finally { setBusy(false); }
  };

  const initialize = () => run(async () => {
    const id = newID.trim();
    setMessage("创建比赛…");
    await createCompetition(session, id, id);
    setMessage("创建 2 队 + 2 题…");
    const teamA = await createTeam(session, `${id}-team-a`, `${id}-team-a`);
    const teamB = await createTeam(session, `${id}-team-b`, `${id}-team-b`);
    const chSmall = await createChallenge(session, `${id}-small`, `${id}-small`, revisionID.trim());
    const chMixed = await createChallenge(session, `${id}-mixed`, `${id}-mixed`, revisionID.trim());
    let c = await getCompetition(session, id);
    await addTeamToCompetition(session, id, teamA.id, c.version);
    await addTeamToCompetition(session, id, teamB.id, c.version);
    await addChallengeToCompetition(session, id, chSmall.id, c.version);
    await addChallengeToCompetition(session, id, chMixed.id, c.version);
    setMessage("冻结比赛…");
    c = await freezeCompetition(session, id, c.version);
    setMessage("preflight 校验…");
    let report = await runPreflight(session, id, c.version);
    for (let i = 0; i < 40 && !report.checks.every((check) => check.state === "passed"); i++) {
      await new Promise((resolve) => setTimeout(resolve, 500));
      report = await runPreflight(session, id, c.version);
    }
    const failed = report.checks.filter((check) => check.state !== "passed");
    if (failed.length > 0) throw new Error("preflight 未通过：" + failed.map((check) => check.name).join("、"));
    setMessage("开始准备沙箱…");
    const prep = await beginPreparation(session, id, c.version, report.id);
    setPreparation(await getPreparation(session, id, prep.id));
    setCompetition(await getCompetition(session, id));
    setNewID("");
  }, "已初始化并开始准备");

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

  const state = competition?.state;

  return <div className="admin-stack">
    <Card>
      <div className="card-head"><h3>比赛</h3><Button variant="ghost" onClick={load}><ArrowClockwise /></Button></div>
      {competitions.length === 0
        ? <p className="muted">还没有比赛。先在「场景」发布一个场景，再在下方初始化比赛。</p>
        : <Table.Root size="1">
          <Table.Header><Table.Row>
            <Table.ColumnHeaderCell>ID</Table.ColumnHeaderCell>
            <Table.ColumnHeaderCell>状态</Table.ColumnHeaderCell>
            <Table.ColumnHeaderCell>version</Table.ColumnHeaderCell>
          </Table.Row></Table.Header>
          <Table.Body>
            {competitions.map((c) => <Table.Row key={c.id} onClick={() => select(c.id)} style={{ cursor: "pointer", background: c.id === selectedID ? "var(--panel-2)" : undefined }}>
              <Table.Cell><strong>{c.id}</strong></Table.Cell>
              <Table.Cell><Badge color={stateColor(c.state)}>{c.state}</Badge></Table.Cell>
              <Table.Cell>{c.version}</Table.Cell>
            </Table.Row>)}
          </Table.Body>
        </Table.Root>}
    </Card>

    <Card>
      <div className="card-head"><h3>初始化比赛</h3></div>
      <p className="muted">输入比赛 ID，自动建 2 队 2 题并 freeze + prepare。</p>
      <div className="form-grid">
        <label>场景 revision<TextField.Root value={revisionID} readOnly placeholder="先在「场景」点选一条记录" /></label>
        <label>比赛 ID<TextField.Root value={newID} onChange={(e) => setNewID(e.target.value)} placeholder="pilot-xxx" /></label>
      </div>
      <Button onClick={initialize} disabled={busy || !newID.trim() || !revisionID}>初始化</Button>
    </Card>

    {competition && <Card>
      <div className="card-head"><h3>比赛详情</h3><Badge color={stateColor(state ?? "")}>{state}</Badge><span className="muted">version {competition.version}</span></div>
      {items.length > 0 && <p className="muted">准备 {readyItems}/{items.length} 就绪{allReady ? " ✓" : ""}{failedItems > 0 ? `，${failedItems} 失败` : ""}</p>}
      <div className="action-row">
        {state === "preparing" && allReady && <Button onClick={() => drive((c) => readyCompetition(session, c.id, c.version, preparation!.preparation.id), "已 ready")} disabled={busy}>ready</Button>}
        {state === "ready" && <Button onClick={() => drive((c) => openCompetition(session, c.id, c.version), "已 open")} disabled={busy}>open</Button>}
        {state === "running" && <Button onClick={() => drive((c) => endCompetition(session, c.id, c.version), "已 end")} disabled={busy}>end</Button>}
        {state === "ended" && <Button onClick={() => drive((c) => destroyCompetition(session, c.id, c.version), "已 destroy")} disabled={busy}>destroy</Button>}
        {(state === "ended" || state === "aborted") && <Button onClick={() => drive((c) => archiveCompetition(session, c.id, c.version), "已 archive")} disabled={busy}>archive</Button>}
      </div>
      {items.length > 0 && <Table.Root size="1">
        <Table.Header><Table.Row>
          <Table.ColumnHeaderCell>队伍</Table.ColumnHeaderCell>
          <Table.ColumnHeaderCell>题目</Table.ColumnHeaderCell>
          <Table.ColumnHeaderCell>阶段</Table.ColumnHeaderCell>
          <Table.ColumnHeaderCell>attempt</Table.ColumnHeaderCell>
        </Table.Row></Table.Header>
        <Table.Body>
          {items.map((item) => <Table.Row key={item.id}>
            <Table.Cell>{item.team_id}</Table.Cell>
            <Table.Cell>{item.challenge_id}</Table.Cell>
            <Table.Cell><Badge color={item.stage === "ready" ? "green" : item.stage === "failed" ? "red" : "amber"}>{item.stage}</Badge>{item.failure_message && <span className="error"> {item.failure_message}</span>}</Table.Cell>
            <Table.Cell>{item.attempt}</Table.Cell>
          </Table.Row>)}
        </Table.Body>
      </Table.Root>}
    </Card>}

    {message && <p className="action-message">{message}</p>}
    {error && <p className="action-message error">{error}</p>}
  </div>;
}
