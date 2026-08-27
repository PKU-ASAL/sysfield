import { useEffect, useState } from "react";
import { Badge, Button, SegmentedControl, TextField } from "@radix-ui/themes";
import { ArrowClockwise, SignOut, UploadSimple } from "@phosphor-icons/react";
import type { ConsoleSession } from "../api/types";
import {
  addChallengeToCompetition, addTeamToCompetition, archiveCompetition, beginPreparation,
  createChallenge, createCompetition, createTeam, destroyCompetition, endCompetition,
  freezeCompetition, getCompetition, getPreparation, openCompetition, publishBundle, readyCompetition,
  runPreflight, type Competition, type PreparationView,
} from "../api/admin";

export function AdminConsole({ session, onExit }: { session: ConsoleSession; onExit: () => void }) {
  const [view, setView] = useState<"scenarios" | "competitions">("scenarios");
  const [revisionID, setRevisionID] = useState("");
  return <main className="admin-shell">
    <header className="topbar">
      <div className="brand"><span>CF</span> CyberField 管理台</div>
      <div className="room-identity"><strong>{session.role}</strong><small>管理员视图</small></div>
      <div className="top-actions"><Button variant="ghost" onClick={onExit} title="退出"><SignOut /></Button></div>
    </header>
    <div className="admin-nav">
      <SegmentedControl.Root value={view} onValueChange={(value) => setView(value as typeof view)}>
        <SegmentedControl.Item value="scenarios">场景发布</SegmentedControl.Item>
        <SegmentedControl.Item value="competitions">比赛管理</SegmentedControl.Item>
      </SegmentedControl.Root>
    </div>
    {view === "scenarios"
      ? <ScenariosTab session={session} revisionID={revisionID} onPublished={setRevisionID} />
      : <CompetitionsTab session={session} revisionID={revisionID} />}
  </main>;
}

function ScenariosTab({ session, revisionID, onPublished }: { session: ConsoleSession; revisionID: string; onPublished: (id: string) => void }) {
  const [scenarioID, setScenarioID] = useState("");
  const [file, setFile] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<string>();
  const [error, setError] = useState<string>();

  const publish = async () => {
    if (!scenarioID.trim() || !file) return;
    setBusy(true); setResult(undefined); setError(undefined);
    try {
      const revision = await publishBundle(session, scenarioID.trim(), file);
      onPublished(revision.id);
      setResult(`已发布 revision ${revision.id}（已填入比赛管理）`);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "发布失败");
    } finally { setBusy(false); }
  };

  return <section className="admin-panel">
    <h2>发布场景</h2>
    <p>上传预构建的场景 bundle（.tar.gz）。bundle 内必须含 scenario.yaml，且 name 与场景 ID 一致。</p>
    <label>场景 ID</label>
    <TextField.Root value={scenarioID} onChange={(event) => setScenarioID(event.target.value)} placeholder="campaign-L3-easy" />
    <label>Bundle 文件</label>
    <input type="file" accept=".tar.gz,.tgz,application/gzip" onChange={(event) => setFile(event.target.files?.[0])} />
    <Button onClick={publish} disabled={busy || !scenarioID.trim() || !file}><UploadSimple /> 发布</Button>
    {result && <p className="action-message">{result}</p>}
    {error && <p className="action-message error">{error}</p>}
    {revisionID && <p className="action-message">当前 revision：<code>{revisionID}</code></p>}
  </section>;
}

function CompetitionsTab({ session, revisionID }: { session: ConsoleSession; revisionID: string }) {
  const [competitionID, setCompetitionID] = useState("");
  const [competition, setCompetition] = useState<Competition>();
  const [preparation, setPreparation] = useState<PreparationView>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();

  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setBusy(true); setMessage(undefined); setError(undefined);
    try { await fn(); setMessage(ok); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "操作失败"); }
    finally { setBusy(false); }
  };

  const refresh = async () => {
    if (!competitionID.trim()) return;
    const c = await getCompetition(session, competitionID.trim());
    setCompetition(c);
    return c;
  };

  const initialize = () => run(async () => {
    const id = competitionID.trim();
    await createCompetition(session, id, id);
    const teamA = await createTeam(session, `${id}-team-a`, `${id}-team-a`);
    const teamB = await createTeam(session, `${id}-team-b`, `${id}-team-b`);
    const chSmall = await createChallenge(session, `${id}-small`, `${id}-small`, revisionID.trim());
    const chMixed = await createChallenge(session, `${id}-mixed`, `${id}-mixed`, revisionID.trim());
    let c = await getCompetition(session, id);
    await addTeamToCompetition(session, id, teamA.id, c.version);
    await addTeamToCompetition(session, id, teamB.id, c.version);
    await addChallengeToCompetition(session, id, chSmall.id, c.version);
    await addChallengeToCompetition(session, id, chMixed.id, c.version);
    c = await freezeCompetition(session, id, c.version);
    let report = await runPreflight(session, id, c.version);
    for (let i = 0; i < 40 && !report.checks.every((check) => check.state === "passed"); i++) {
      await new Promise((resolve) => setTimeout(resolve, 500));
      report = await runPreflight(session, id, c.version);
    }
    const prep = await beginPreparation(session, id, c.version, report.id);
    setPreparation(await getPreparation(session, id, prep.id));
    setCompetition(await getCompetition(session, id));
  }, "已初始化并开始准备");

  const drive = (action: (c: Competition) => Promise<unknown>, ok: string) => run(async () => {
    if (!competition) return;
    await action(competition);
    setCompetition(await getCompetition(session, competition.id));
  }, ok);

  const state = competition?.state;
  const items = preparation?.items ?? [];
  const readyItems = items.filter((item) => item.stage === "ready").length;
  const failedItems = items.filter((item) => item.stage === "failed").length;
  const allReady = items.length > 0 && readyItems === items.length;

  // Auto-poll the preparation while it is converging; stop once everything is ready.
  useEffect(() => {
    if (!competition || competition.state !== "preparing" || !preparation || allReady) return;
    const timer = setInterval(() => {
      getPreparation(session, competition.id, preparation.preparation.id)
        .then(setPreparation).catch(() => {});
    }, 2000);
    return () => clearInterval(timer);
  }, [competition?.state, preparation?.preparation.id, allReady, session]);

  return <section className="admin-panel">
    <h2>比赛管理</h2>
    {!revisionID && <p>先在「场景发布」上传场景 bundle，revision ID 会自动填入这里。</p>}
    <div className="admin-row">
      <TextField.Root value={competitionID} onChange={(event) => setCompetitionID(event.target.value)} placeholder="比赛 ID（例如 pilot-xxx）" />
      <TextField.Root value={revisionID} readOnly placeholder="场景 revision ID（从「场景发布」填入）" />
    </div>
    <div className="admin-row">
      <Button onClick={initialize} disabled={busy || !competitionID.trim() || !revisionID.trim()}>初始化（2队2题 + freeze + prepare）</Button>
      <Button variant="soft" onClick={() => run(refresh, "已刷新")} disabled={!competitionID.trim()}><ArrowClockwise /> 刷新状态</Button>
    </div>

    {competition && <div className="admin-state">
      <Badge color={state === "archived" ? "gray" : state === "running" ? "green" : "amber"}>{state}</Badge>
      <span>version {competition.version}</span>
      {items.length > 0 && <span>准备 {readyItems}/{items.length} 就绪{allReady ? " ✓" : ""}{failedItems > 0 ? `，${failedItems} 失败` : ""}</span>}
    </div>}

    {competition && <div className="admin-row">
      {state === "preparing" && allReady && <Button onClick={() => drive((c) => readyCompetition(session, c.id, c.version, preparation!.preparation.id), "已 ready")} disabled={busy}>ready</Button>}
      {state === "ready" && <Button onClick={() => drive((c) => openCompetition(session, c.id, c.version), "已 open")} disabled={busy}>open</Button>}
      {state === "running" && <Button onClick={() => drive((c) => endCompetition(session, c.id, c.version), "已 end")} disabled={busy}>end</Button>}
      {state === "ended" && <Button onClick={() => drive((c) => destroyCompetition(session, c.id, c.version), "已 destroy")} disabled={busy}>destroy</Button>}
      {(state === "ended" || state === "aborted") && <Button onClick={() => drive((c) => archiveCompetition(session, c.id, c.version), "已 archive")} disabled={busy}>archive</Button>}
    </div>}

    {items.length > 0 && <ul className="prep-list">
      {items.map((item) => <li key={item.id}>{item.team_id} / {item.challenge_id}: <Badge color={item.stage === "ready" ? "green" : item.stage === "failed" ? "red" : "amber"}>{item.stage}</Badge>{item.failure_message && <span className="error">{item.failure_message}</span>}</li>)}
    </ul>}

    {message && <p className="action-message">{message}</p>}
    {error && <p className="action-message error">{error}</p>}
  </section>;
}
