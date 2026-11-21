import { api } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { AssignmentSummary, FlagProgress } from "../../types";

export type ProgressEntry = { data?: FlagProgress; error?: boolean };

export function useRoadmapProgress(
  identity: string,
  assignments: AssignmentSummary[],
) {
  const targets = assignments.filter(
    (assignment) => assignment.seat_role === "red" && !assignment.retired,
  );
  const key = JSON.stringify(
    targets
      .map((assignment) => [assignment.assignment_id, assignment.generation])
      .sort(),
  );
  return useResource(
    `roadmap-progress:${identity}:${key}`,
    async () => {
      const results: Record<string, ProgressEntry> = {};
      for (let offset = 0; offset < targets.length; offset += 4) {
        await Promise.all(
          targets.slice(offset, offset + 4).map(async (assignment) => {
            try {
              const data = await api.get<FlagProgress>(
                `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}/progress`,
              );
              results[assignment.assignment_id] = { data };
            } catch {
              results[assignment.assignment_id] = { error: true };
            }
          }),
        );
      }
      return results;
    },
    15000,
  );
}
