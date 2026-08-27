import { useState } from "react";
import { Theme } from "@radix-ui/themes";
import type { ConsoleSession } from "../api/types";
import { AdminConsole } from "./AdminConsole";
import { Login } from "./Login";
import { RoomConsole } from "./RoomConsole";

export function App() {
  const [session, setSession] = useState<ConsoleSession>();
  return <Theme appearance="dark" accentColor="jade" grayColor="sage" radius="small" scaling="95%">
    {session
      ? session.role === "admin" ? <AdminConsole session={session} onExit={() => setSession(undefined)} /> : <RoomConsole session={session} onExit={() => setSession(undefined)} />
      : <Login onConnect={setSession} />}
  </Theme>;
}
