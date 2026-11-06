import { Button } from "../../components/ui/button";
import type { BuildScenario, ReleaseMode, ReleaseRule } from "../../types";
export const releaseModes: { value: ReleaseMode; label: string }[] = [
  { value: "auto", label: "按前置条件开放" },
  { value: "force_open", label: "统一开放（跳过前置条件）" },
  { value: "force_closed", label: "统一关闭" },
];
export const defaultRelease = (): ReleaseRule => ({
  mode: "auto",
  prerequisite_revision_ids: [],
});
export function ReleaseRules({
  scenarios,
  onChange,
  disabled = false,
  prerequisites = scenarios,
  reorder = true,
}: {
  scenarios: BuildScenario[];
  onChange: (value: BuildScenario[]) => void;
  disabled?: boolean;
  prerequisites?: BuildScenario[];
  reorder?: boolean;
}) {
  function update(id: string, rule: ReleaseRule) {
    onChange(
      scenarios.map((s) =>
        s.revision_id === id ? { ...s, release: rule } : s,
      ),
    );
  }
  function move(index: number, offset: number) {
    const next = [...scenarios];
    [next[index], next[index + offset]] = [next[index + offset], next[index]];
    onChange(next);
  }
  return (
    <fieldset disabled={disabled} className="space-y-4 rounded-lg border p-4">
      <legend className="px-2 font-medium">发布顺序与前置条件</legend>
      <p className="text-sm text-muted-foreground">
        排序只影响展示；全部前置题的所有 flag
        完成后，本对局才解锁。开放不自动切换环境，前置关系不得循环。
      </p>
      {scenarios.map((s, index) => {
        const rule = s.release ?? defaultRelease();
        return (
          <div key={s.revision_id} className="space-y-3 rounded-md border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="min-w-0 flex-1 break-all font-medium">
                {index + 1}. {s.display_name}
                <span
                  className="ml-2 text-xs font-normal text-muted-foreground"
                  title={s.revision_id}
                >
                  {s.revision_id.slice(0, 12)}
                </span>
              </span>
              {reorder && (
                <>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-label={`上移 ${s.display_name}`}
                    disabled={disabled || index === 0}
                    onClick={() => move(index, -1)}
                  >
                    上移
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-label={`下移 ${s.display_name}`}
                    disabled={disabled || index === scenarios.length - 1}
                    onClick={() => move(index, 1)}
                  >
                    下移
                  </Button>
                </>
              )}
            </div>
            <label className="flex flex-wrap items-center gap-2 text-sm">
              发布模式
              <select
                className="rounded border bg-background p-2"
                aria-label={`${s.display_name} 发布模式`}
                value={rule.mode}
                onChange={(e) =>
                  update(s.revision_id, {
                    ...rule,
                    mode: e.target.value as ReleaseMode,
                  })
                }
              >
                {releaseModes.map((m) => (
                  <option key={m.value} value={m.value}>
                    {m.label}
                  </option>
                ))}
              </select>
            </label>
            <fieldset className="flex flex-wrap gap-3">
              <legend className="mb-2 text-sm">必须先完成（全部满足）</legend>
              {prerequisites
                .filter((p) => p.revision_id !== s.revision_id)
                .map((p) => (
                  <label
                    key={p.revision_id}
                    className="flex min-w-0 items-center gap-2 break-all text-sm"
                  >
                    <input
                      type="checkbox"
                      aria-label={`${s.display_name} 依赖 ${p.display_name}`}
                      checked={rule.prerequisite_revision_ids.includes(
                        p.revision_id,
                      )}
                      onChange={(e) =>
                        update(s.revision_id, {
                          ...rule,
                          prerequisite_revision_ids: e.target.checked
                            ? [...rule.prerequisite_revision_ids, p.revision_id]
                            : rule.prerequisite_revision_ids.filter(
                                (id) => id !== p.revision_id,
                              ),
                        })
                      }
                    />
                    <span>
                      {p.display_name}{" "}
                      <span
                        className="text-xs text-muted-foreground"
                        title={p.revision_id}
                      >
                        {p.revision_id.slice(0, 12)}
                      </span>
                    </span>
                  </label>
                ))}
              {prerequisites.length === 1 && (
                <span className="text-sm text-muted-foreground">
                  无其他赛题
                </span>
              )}
            </fieldset>
          </div>
        );
      })}
    </fieldset>
  );
}
