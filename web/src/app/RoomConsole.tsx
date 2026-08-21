import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { Badge, Button } from "@radix-ui/themes";
import { ArrowClockwise, DownloadSimple, SignOut, Warning } from "@phosphor-icons/react";
import { ApiError } from "../api/client";
import { getRoom } from "../api/rooms";
import type { ConsoleSession, RoomNode, RoomSnapshot } from "../api/types";
import { useRoomEvents } from "../realtime/useRoomEvents";

const RoomCanvas = lazy(() => import("../phaser/RoomCanvas").then((module) => ({ default: module.RoomCanvas })));

export function RoomConsole({ session, onExit }: { session: ConsoleSession; onExit: () => void }) {
  const [room, setRoom] = useState<RoomSnapshot>();
  const [selected, setSelected] = useState<string>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(true);
  const load = useCallback(async () => {
    setLoading(true); setError(undefined);
    try { setRoom(await getRoom(session)); }
    catch (reason) { setError(reason instanceof ApiError ? `${reason.code}: ${reason.message}` : "无法连接 CyberField API"); }
    finally { setLoading(false); }
  }, [session]);
  useEffect(() => { void load(); }, [load]);
  const streamState = useRoomEvents(session, setRoom);
  const node: RoomNode | undefined = room?.topology.nodes.find((item) => item.id === selected) ?? room?.topology.nodes[0];

  return <main className="console-shell">
    <header className="topbar">
      <div className="brand"><span>CF</span> CyberField</div>
      <div className="room-identity"><strong>{session.assignmentID}</strong><small>{session.role === "admin" ? "管理员视图" : "团队房间"}</small></div>
      <div className="top-actions"><Button variant="soft" onClick={() => void load()} title="刷新"><ArrowClockwise /></Button><Button variant="ghost" onClick={onExit} title="退出"><SignOut /></Button></div>
    </header>
    {loading && <section className="loading" aria-live="polite"><div /><div /><div /></section>}
    {error && <section className="error-state"><Warning size={28} /><h2>房间暂时不可用</h2><p>{error}</p><Button onClick={() => void load()}>重试</Button></section>}
    {room && !loading && <div className="workspace">
      <section className="scene-panel">
        <div className="scene-heading"><div><small>REVISION</small><strong>{room.revision}</strong></div><Badge color={node?.state === "ready" ? "green" : "amber"}>{node?.state ?? "empty"}</Badge></div>
        <Suspense fallback={<div className="canvas-loading">正在加载拓扑引擎</div>}><RoomCanvas room={room} onSelect={setSelected} /></Suspense>
        <div className="scene-status"><span className={`stream-${streamState}`}>{streamState === "live" ? "实时" : streamState === "connecting" ? "连接中" : "已降级"}</span><span>{room.topology.nodes.length} 节点</span><span>{room.topology.links.length} 链路</span><span>观测于 {formatTime(room.last_observed_at)}</span></div>
      </section>
      <aside className="detail-panel">
        <section className="node-detail"><small>当前节点</small><h2>{node?.label ?? "暂无节点"}</h2>{node && <dl><div><dt>类型</dt><dd>{node.kind}</dd></div><div><dt>状态</dt><dd>{node.state}</dd></div><div><dt>代次</dt><dd>{node.generation}</dd></div></dl>}</section>
        <section className="actions"><h3>房间操作</h3><Button disabled={!room.capabilities.profile}><DownloadSimple /> 下载连接配置</Button><Button variant="soft" disabled={!room.capabilities.canary}>提交 Canary</Button><p>敏感操作由控制台确认并通过 API 执行，不在拓扑场景内执行。</p></section>
        <section className="event-list"><h3>最近事件</h3>{room.events.length === 0 ? <p>尚无事件</p> : room.events.slice(0, 6).map((event) => <article key={event.id}><strong>{event.type}</strong><span>{event.state ?? "updated"}</span><time>{formatTime(event.occurred_at)}</time></article>)}</section>
        {session.role === "admin" && room.observation_refs && <section className="observations"><h3>观测引用</h3>{room.observation_refs.map((ref) => <article key={ref.id}><strong>{ref.kind}</strong><span>{ref.summary || ref.state}</span></article>)}</section>}
      </aside>
    </div>}
  </main>;
}

function formatTime(value?: string) { return value ? new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(new Date(value)) : "未知"; }
