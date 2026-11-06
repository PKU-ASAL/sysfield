import type { BuildScenario, CampaignScenario, ReleaseRule } from "../../types";
import { ReleaseRules, defaultRelease } from "./release-rules";
export function ImportReleaseRules({
  selected,
  existing,
  rules,
  onChange,
  disabled,
}: {
  selected: BuildScenario[];
  existing: CampaignScenario[];
  rules: Record<string, ReleaseRule>;
  onChange: (rules: Record<string, ReleaseRule>) => void;
  disabled: boolean;
}) {
  const fresh = selected.filter(
    (s) => !existing.some((e) => e.revision_id === s.revision_id),
  );
  if (!fresh.length) return null;
  return (
    <ReleaseRules
      scenarios={fresh.map((s) => ({
        ...s,
        release: rules[s.revision_id] ?? defaultRelease(),
      }))}
      prerequisites={[...existing, ...fresh]}
      reorder={false}
      disabled={disabled}
      onChange={(next) =>
        onChange({
          ...rules,
          ...Object.fromEntries(
            next.map((s) => [s.revision_id, s.release ?? defaultRelease()]),
          ),
        })
      }
    />
  );
}
