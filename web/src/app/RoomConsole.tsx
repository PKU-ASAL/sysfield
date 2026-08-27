import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { Download, LogOut, RefreshCw, TriangleAlert } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { createConnection, downloadConnectionProfile, submitCanary, waitForConnectionActive } from "../api/actions";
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
  const [canaryInput, setCanaryInput] = useState("");
  const [actionBusy, setActionBusy] = useState(false);
  const [actionMessage, setActionMessage] = useState<string>();
  const load = useCallback(async () => {
    setLoading(true); setError(undefined);
    try { setRoom(await getRoom(session)); }
    catch (reason) { setError(reason instanceof ApiError ? `${reason.code}: ${reason.message}` : "无法连接 CyberField API"); }
    finally { setLoading(false); }
  }, [session]);
  useEffect(() => { void load(); }, [load]);
  const streamState = useRoomEvents(session, setRoom);
  const node: RoomNode | undefined = room?.topology.nodes.find((item) => item.id === selected) ?? room?.topology.nodes[0];

  const runAction = async (action: () => Promise<string>) => {
    setActionBusy(true); setActionMessage(undefined);
    try { setActionMessage(await action()); }
    catch (reason) { setActionMessage(reason instanceof ApiError ? `${reason.code}: ${reason.message}` : "操作失败"); }
    finally { setActionBusy(false); }
  };

  const handleDownloadProfile = () => void runAction(async () => {
    const connection = await createConnection(session);
    if (!connection.profile_token) return "连接已建立，等待配置下发后重试下载";
    const active = await waitForConnectionActive(session, connection.id);
    if (!active) return "连接未能就绪，请稍后重试";
    const profile = await downloadConnectionProfile(session, connection.id, connection.profile_token);
    triggerDownload(profile, "cyberfield.conf");
    return "连接配置已下载";
  });

  const handleSubmitCanary = () => {
    if (!room?.challenge_id || !canaryInput.trim()) return;
    void runAction(async () => {
      const result = await submitCanary(session, room.challenge_id, canaryInput.trim());
      setCanaryInput("");
      return `Canary 已提交（${result.state}）`;
    });
  };

  return (
    <main className="min-h-dvh flex flex-col">
      <header className="flex items-center justify-between px-6 h-16 border-b shrink-0">
        <div className="flex items-center gap-2.5 font-bold">
          <span className="grid place-items-center size-7 border border-primary text-primary rounded-md text-[11px] font-mono">CF</span>
          CyberField
        </div>
        <div className="flex items-baseline gap-3 text-sm text-muted-foreground">
          <strong className="text-foreground">{session.assignmentID}</strong>
          <small>{session.role === "admin" ? "管理员视图" : "团队房间"}</small>
        </div>
        <div className="flex gap-2">
          <Button variant="ghost" size="icon" onClick={() => void load()} title="刷新"><RefreshCw /></Button>
          <Button variant="ghost" size="icon" onClick={onExit} title="退出"><LogOut /></Button>
        </div>
      </header>

      {loading && (
        <div className="flex-1 grid gap-3 p-12 content-start" aria-live="polite">
          {[0, 1, 2].map((i) => <div key={i} className="h-6 bg-muted rounded-md animate-pulse" style={{ width: `${100 - i * 25}%` }} />)}
        </div>
      )}

      {error && (
        <div className="flex-1 grid place-items-center text-center p-12">
          <div className="max-w-sm">
            <TriangleAlert className="size-7 mx-auto text-destructive mb-3" />
            <h2 className="text-xl font-semibold mb-2">房间暂时不可用</h2>
            <p className="text-muted-foreground mb-4">{error}</p>
            <Button onClick={() => void load()}>重试</Button>
          </div>
        </div>
      )}

      {room && !loading && (
        <div className="flex-1 min-h-0 flex">
          <section className="flex-1 min-w-0 flex flex-col border-r">
            <div className="flex items-center justify-between px-5 py-4 border-b">
              <div className="flex items-baseline gap-3">
                <small className="text-muted-foreground font-mono text-[10px]">REVISION</small>
                <strong className="font-mono">{room.revision}</strong>
              </div>
              <Badge variant={node?.state === "ready" ? "default" : "outline"}>{node?.state ?? "empty"}</Badge>
            </div>
            <div className="flex-1 min-h-0">
              <Suspense fallback={<div className="grid place-items-center h-full text-muted-foreground text-sm">正在加载拓扑引擎</div>}>
                <RoomCanvas room={room} onSelect={setSelected} />
              </Suspense>
            </div>
            <div className="flex items-center gap-6 px-5 py-3 border-t text-muted-foreground text-[11px] font-mono">
              <span className={streamState === "live" ? "text-primary" : "text-destructive"}>{streamState === "live" ? "实时" : streamState === "connecting" ? "连接中" : "已降级"}</span>
              <span>{room.topology.nodes.length} 节点</span>
              <span>{room.topology.links.length} 链路</span>
              <span>观测于 {formatTime(room.last_observed_at)}</span>
            </div>
          </section>

          <aside className="w-[340px] shrink-0 overflow-y-auto bg-muted/20">
            <section className="p-6 border-b">
              <small className="text-primary">当前节点</small>
              <h2 className="text-2xl font-semibold my-2">{node?.label ?? "暂无节点"}</h2>
              {node && (
                <dl>
                  {[["类型", node.kind], ["状态", node.state], ["代次", String(node.generation)]].map(([k, v]) => (
                    <div key={k} className="grid grid-cols-[1fr_auto] py-2">
                      <dt className="text-muted-foreground">{k}</dt>
                      <dd className="font-mono">{v}</dd>
                    </div>
                  ))}
                </dl>
              )}
            </section>

            <section className="p-6 border-b grid gap-2.5">
              <h3 className="text-sm font-semibold">房间操作</h3>
              <Button onClick={handleDownloadProfile} disabled={actionBusy}><Download /> 下载连接配置</Button>
              <Input value={canaryInput} onChange={(event) => setCanaryInput(event.target.value)} placeholder="canary{...}" disabled={!room.capabilities.canary} />
              <Button variant="secondary" onClick={handleSubmitCanary} disabled={actionBusy || !room.capabilities.canary || !canaryInput.trim()}>提交 Canary</Button>
              {actionMessage && <p className="text-sm" aria-live="polite">{actionMessage}</p>}
              <p className="text-muted-foreground text-xs leading-relaxed">敏感操作由控制台确认并通过 API 执行，不在拓扑场景内执行。</p>
            </section>

            <section className="p-6 border-b">
              <h3 className="text-sm font-semibold mb-4">最近事件</h3>
              {room.events.length === 0 ? <p className="text-muted-foreground text-sm">尚无事件</p> : room.events.slice(0, 6).map((event) => (
                <div key={event.id} className="grid grid-cols-[1fr_auto] gap-1 py-2.5">
                  <strong className="text-xs">{event.type}</strong>
                  <span className="text-muted-foreground text-xs">{event.state ?? "updated"}</span>
                  <time className="col-span-2 text-muted-foreground/70 font-mono text-[10px]">{formatTime(event.occurred_at)}</time>
                </div>
              ))}
            </section>

            {session.role === "admin" && room.observation_refs && (
              <section className="p-6">
                <h3 className="text-sm font-semibold mb-4">观测引用</h3>
                {room.observation_refs.map((ref) => (
                  <div key={ref.id} className="grid grid-cols-[1fr_auto] gap-1 py-2.5">
                    <strong className="text-xs">{ref.kind}</strong>
                    <span className="text-muted-foreground text-xs">{ref.summary || ref.state}</span>
                  </div>
                ))}
              </section>
            )}
          </aside>
        </div>
      )}
    </main>
  );
}

function formatTime(value?: string) { return value ? new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(new Date(value)) : "未知"; }

function triggerDownload(content: string, filename: string) {
  const blob = new Blob([content], { type: "application/wireguard" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.click();
  URL.revokeObjectURL(url);
}
