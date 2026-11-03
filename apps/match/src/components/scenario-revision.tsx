import type { ScenarioSummary } from "../types";
import { fmtTime, shortRev } from "../lib/format";

// Revision remains the selection identity; backend is an author declaration.
export function ScenarioRevision({
  scenario,
}: {
  scenario: Pick<ScenarioSummary, "revision_id" | "substrate" | "published_at">;
}) {
  const backend = {
    docker: "Docker",
    libvirt: "libvirt / KVM",
    firecracker: "Firecracker",
    mixed: "Docker + Firecracker",
  };
  return (
    <>
      <span className="block text-xs text-muted-foreground">
        {scenario.substrate ? backend[scenario.substrate] : "后端未声明"}
      </span>
      <span
        className="block break-all font-mono text-xs text-muted-foreground"
        title={scenario.revision_id}
      >
        {shortRev(scenario.revision_id)}
      </span>
      {scenario.published_at && (
        <span className="block text-xs text-muted-foreground">
          发布于 {fmtTime(scenario.published_at)}
        </span>
      )}
    </>
  );
}
