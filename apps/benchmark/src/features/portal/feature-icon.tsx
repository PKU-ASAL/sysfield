import type { LucideIcon } from "lucide-react";

export type FeatureTone = "network" | "task" | "observe" | "research";

/** Small content-category markers; never used as security/status indicators. */
export function FeatureIcon({
  icon: Icon,
  tone,
  compact = false,
}: {
  icon: LucideIcon;
  tone: FeatureTone;
  compact?: boolean;
}) {
  return (
    <span
      className={`portal-feature-icon${compact ? " is-compact" : ""}`}
      data-tone={tone}
      aria-hidden="true"
    >
      <Icon size={compact ? 16 : 20} strokeWidth={1.6} />
    </span>
  );
}
