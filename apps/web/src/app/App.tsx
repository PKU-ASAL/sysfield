import { useState } from "react";
import { listScenarios } from "../api/admin";
import { ApiError } from "../api/client";
import { getRoom } from "../api/rooms";
import type { ConsoleSession } from "../api/types";
import { AdminConsole } from "./AdminConsole";
import { Login } from "./Login";
import { RoomConsole } from "./RoomConsole";

export function App() {
  const [session, setSession] = useState<ConsoleSession>();
  const [connectError, setConnectError] = useState<string>();

  const connect = async (candidate: ConsoleSession) => {
    setConnectError(undefined);
    try {
      // 轻量校验：ping 一个端点确认 token 与地址可用
      if (candidate.role === "admin") await listScenarios(candidate);
      else await getRoom(candidate);
      setSession(candidate);
    } catch (reason) {
      setConnectError(reason instanceof ApiError ? `${reason.code}: ${reason.message}` : "无法连接控制平面");
    }
  };

  return <div className="dark">
    {session
      ? session.role === "admin" ? <AdminConsole session={session} onExit={() => setSession(undefined)} /> : <RoomConsole session={session} onExit={() => setSession(undefined)} />
      : <Login onConnect={connect} error={connectError} />}
  </div>;
}
