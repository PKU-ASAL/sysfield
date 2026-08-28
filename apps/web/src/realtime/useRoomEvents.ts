import { useEffect, useRef, useState } from "react";
import type { ConsoleSession, RoomSnapshot } from "../api/types";
import { streamRoomEvents } from "./roomEvents";

export function useRoomEvents(session: ConsoleSession, onSnapshot: (room: RoomSnapshot) => void) {
  const [state, setState] = useState<"connecting" | "live" | "degraded">("connecting");
  const lastID = useRef<string | undefined>(undefined);
  useEffect(() => {
    const controller = new AbortController();
    let retry: number | undefined;
    const connect = () => void streamRoomEvents(session, {
      signal: controller.signal,
      lastEventID: lastID.current,
      onSnapshot: (room, id) => { lastID.current = id; setState("live"); onSnapshot(room); },
      onDegraded: () => setState("degraded"),
    }).catch(() => {
      if (!controller.signal.aborted) { setState("degraded"); retry = window.setTimeout(connect, 3000); }
    });
    connect();
    return () => { controller.abort(); if (retry) window.clearTimeout(retry); };
  }, [session, onSnapshot]);
  return state;
}
