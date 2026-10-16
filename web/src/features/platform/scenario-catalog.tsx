import { errorMessage } from "../../lib/errors";
import { useCallback, useEffect, useRef, useState } from "react";
import { FolderUp, Trash2 } from "lucide-react";
import { adminApi } from "../../lib/api";
import type { ScenarioList, RemoveScenariosResult } from "../../types";
import { shortRev } from "../../lib/format";
import { notify } from "../../lib/notify";
import { Button } from "../../components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
} from "../../components/ui/card";
import { Alert, AlertTitle, AlertDescription } from "../../components/ui/alert";
import { ScenarioImportDialog, ScenarioRemoveDialog } from "./scenario-dialogs";

export function ScenarioCatalog() {
  const [scenarios, setScenarios] = useState<ScenarioList["scenarios"]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [pending, setPending] = useState(true);
  const [error, setError] = useState<Error>();
  const [importOpen, setImportOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const version = useRef({ value: 0 });
  const load = useCallback(async (selectRevision?: string) => {
    const request = ++version.current.value;
    setPending(true);
    setError(undefined);
    try {
      const result = await adminApi.get<ScenarioList>("/v1/scenarios");
      if (request !== version.current.value) return;
      const rows = result.scenarios ?? [];
      setScenarios(rows);
      setSelected(
        (current) =>
          new Set(
            rows
              .filter(
                (s) =>
                  current.has(s.revision_id) ||
                  s.revision_id === selectRevision,
              )
              .map((s) => s.revision_id),
          ),
      );
    } catch (cause) {
      if (request !== version.current.value) return;
      const failure = cause instanceof Error ? cause : new Error(String(cause));
      setError(failure);
      throw failure;
    } finally {
      if (request === version.current.value) setPending(false);
    }
  }, []);
  useEffect(() => {
    void load().catch(() => {});
    const requests = version.current;
    return () => {
      requests.value++;
    };
  }, [load]);
  async function remove(revisionIds: string[]) {
    const result = await adminApi.del<RemoveScenariosResult>("/v1/scenarios", {
      revision_ids: revisionIds,
    });
    // Invalidate any older list read before applying the confirmed removal.
    version.current.value++;
    const removed = new Set(result.removed);
    setScenarios((current) =>
      current.filter((s) => !removed.has(s.revision_id)),
    );
    setSelected(
      (current) => new Set([...current].filter((id) => !removed.has(id))),
    );
    try {
      await load();
    } catch {
      notify("赛题已移除，但列表刷新失败，请重试加载。", "error");
    }
    notify(`已移除 ${removed.size} 个赛题`);
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>赛题列表</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={() => setImportOpen(true)}
          >
            <FolderUp />
            导入赛题
          </Button>
          <Button
            variant="destructive"
            size="sm"
            disabled={!selected.size}
            onClick={() => setRemoveOpen(true)}
          >
            <Trash2 />
            移除赛题
          </Button>
        </div>
        {pending && <p role="status">正在加载赛题…</p>}
        {error && (
          <Alert variant="destructive">
            <AlertTitle>赛题列表加载失败</AlertTitle>
            <AlertDescription>{errorMessage(error)}</AlertDescription>
            <Button
              variant="outline"
              disabled={pending}
              onClick={() => void load().catch(() => {})}
            >
              重试加载
            </Button>
          </Alert>
        )}
        {!pending && !error && !scenarios.length && (
          <p className="text-sm text-muted-foreground">暂无已发布赛题。</p>
        )}
        <div className="grid max-h-96 gap-2 overflow-y-auto sm:grid-cols-2">
          {scenarios.map((s) => (
            <label
              key={s.revision_id}
              className="flex cursor-pointer items-start gap-2 rounded-md border p-3 text-sm"
            >
              <input
                type="checkbox"
                className="mt-0.5 accent-primary"
                checked={selected.has(s.revision_id)}
                onChange={() =>
                  setSelected((current) => {
                    const next = new Set(current);
                    if (next.has(s.revision_id)) next.delete(s.revision_id);
                    else next.add(s.revision_id);
                    return next;
                  })
                }
              />
              <span className="min-w-0">
                <span className="font-medium">{s.name || s.revision_id}</span>
                {s.difficulty && (
                  <span className="text-muted-foreground">
                    {" "}
                    · {s.difficulty}
                  </span>
                )}
                <span
                  className="block font-mono text-xs text-muted-foreground"
                  title={s.revision_id}
                >
                  {shortRev(s.revision_id)}
                </span>
              </span>
            </label>
          ))}
        </div>
        <ScenarioImportDialog
          open={importOpen}
          onOpenChange={setImportOpen}
          onPublished={load}
        />
        <ScenarioRemoveDialog
          open={removeOpen}
          onOpenChange={setRemoveOpen}
          scenarios={scenarios.filter((s) => selected.has(s.revision_id))}
          onRemove={remove}
        />
      </CardContent>
    </Card>
  );
}
