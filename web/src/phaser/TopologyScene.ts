import Phaser from "phaser";
import type { RoomSnapshot } from "../api/types";
import { normalizeLayout, stateColor } from "./roomModel";

export class TopologyScene extends Phaser.Scene {
  private snapshot?: RoomSnapshot;
  private onSelect?: (id: string) => void;

  constructor() { super("topology"); }

  setRoom(snapshot: RoomSnapshot, onSelect: (id: string) => void) {
    this.snapshot = snapshot;
    this.onSelect = onSelect;
    if (this.sys.isActive()) this.renderRoom();
  }

  create() { this.cameras.main.setBackgroundColor("#111719"); this.renderRoom(); }

  private renderRoom() {
    this.children.removeAll();
    if (!this.snapshot) return;
    const { width, height } = this.scale;
    const nodes = normalizeLayout(this.snapshot.topology.nodes);
    const byID = new Map(nodes.map((node) => [node.id, node]));
    for (const link of this.snapshot.topology.links) {
      const source = byID.get(link.source); const target = byID.get(link.target);
      if (!source || !target) continue;
      this.add.line(0, 0, source.x * width, source.y * height, target.x * width, target.y * height, 0x3c494d, 0.9).setOrigin(0);
    }
    for (const node of nodes) {
      const x = node.x * width; const y = node.y * height;
      const ring = this.add.circle(x, y, 34, stateColor(node.state), 0.18).setStrokeStyle(2, stateColor(node.state));
      ring.setInteractive({ useHandCursor: true }).on("pointerdown", () => this.onSelect?.(node.id));
      this.add.text(x, y - 2, node.kind.slice(0, 2).toUpperCase(), { fontFamily: "ui-monospace", fontSize: "12px", color: "#e5efec" }).setOrigin(0.5);
      this.add.text(x, y + 50, node.label, { fontFamily: "system-ui", fontSize: "13px", color: "#c6d2cf" }).setOrigin(0.5);
    }
  }
}
