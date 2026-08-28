import { useEffect, useRef } from "react";
import Phaser from "phaser";
import type { RoomSnapshot } from "../api/types";
import { TopologyScene } from "./TopologyScene";

export function RoomCanvas({ room, onSelect }: { room: RoomSnapshot; onSelect: (id: string) => void }) {
  const host = useRef<HTMLDivElement>(null);
  const scene = useRef<TopologyScene | undefined>(undefined);
  useEffect(() => {
    if (!host.current) return;
    const topology = new TopologyScene(); scene.current = topology;
    const game = new Phaser.Game({ type: Phaser.AUTO, parent: host.current, backgroundColor: "#111719", scene: topology, scale: { mode: Phaser.Scale.RESIZE, width: "100%", height: "100%" }, render: { antialias: true } });
    return () => { scene.current = undefined; game.destroy(true); };
  }, []);
  useEffect(() => { scene.current?.setRoom(room, onSelect); }, [room, onSelect]);
  return <div className="room-canvas" ref={host} aria-label="赛题拓扑视图" />;
}
