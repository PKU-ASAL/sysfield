import { useState } from "react";
import { Theme } from "@radix-ui/themes";
import type { ConsoleSession } from "../api/types";
import { Login } from "./Login";
import { RoomConsole } from "./RoomConsole";

export function App() {
  const [session, setSession] = useState<ConsoleSession>();
  return <Theme appearance="dark" accentColor="jade" grayColor="sage" radius="small" scaling="95%">
    {session ? <RoomConsole session={session} onExit={() => setSession(undefined)} /> : <Login onConnect={setSession} />}
  </Theme>;
}
