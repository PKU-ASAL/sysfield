import { useState } from "react";
import type { ConsoleSession } from "../api/types";
import { AdminConsole } from "./AdminConsole";
import { Login } from "./Login";
import { RoomConsole } from "./RoomConsole";

export function App() {
  const [session, setSession] = useState<ConsoleSession>();
  return <div className="dark">
    {session
      ? session.role === "admin" ? <AdminConsole session={session} onExit={() => setSession(undefined)} /> : <RoomConsole session={session} onExit={() => setSession(undefined)} />
      : <Login onConnect={setSession} />}
  </div>;
}
