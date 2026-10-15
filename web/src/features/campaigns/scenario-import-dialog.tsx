import { useState } from "react";
import { Link } from "react-router-dom";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { CampaignScenario, ScenarioList } from "../../types";
import { shortRev } from "../../lib/format";
import { ResourceState } from "../../components/page";
import { Button } from "../../components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "../../components/ui/alert";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "../../components/ui/dialog";

export function CampaignScenarioImportDialog({
  existing,
  onClose,
  onImport,
}: {
  existing: CampaignScenario[];
  onClose: () => void;
  onImport: (scenarios: CampaignScenario[]) => Promise<void>;
}) {
  const catalog = useResource("campaign-scenario-catalog", () =>
    adminApi.get<ScenarioList>("/v1/scenarios"),
  );
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const available = (catalog.data?.scenarios ?? []).filter(
    (s) => !existing.some((e) => e.revision_id === s.revision_id),
  );
  async function submit() {
    setPending(true);
    setError(undefined);
    try {
      await onImport(
        available
          .filter((s) => selected.has(s.revision_id))
          .map((s) => ({
            revision_id: s.revision_id,
            display_name: s.name || s.revision_id,
          })),
      );
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error(String(cause)));
    } finally {
      setPending(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <DialogContent showCloseButton={!pending}>
        <DialogHeader>
          <DialogTitle>从全局赛题导入</DialogTitle>
          <DialogDescription>
            选择已有赛题版本，按列表顺序追加到本场比赛。新版本请先在
            <Link to="/admin/scenarios" className="underline">
              赛题列表
            </Link>
            中发布。
          </DialogDescription>
        </DialogHeader>
        <ResourceState resource={catalog}>
          {!available.length && (
            <p className="text-sm text-muted-foreground">
              暂无可导入的赛题版本。
            </p>
          )}
          <div className="flex max-h-80 flex-col gap-2 overflow-y-auto">
            {available.map((s) => (
              <label
                key={s.revision_id}
                className="flex items-start gap-2 rounded-md border p-3 text-sm"
              >
                <input
                  type="checkbox"
                  disabled={pending}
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
                <span>
                  {s.name || s.revision_id}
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
        </ResourceState>
        {error && (
          <Alert variant="destructive">
            <AlertTitle>导入失败</AlertTitle>
            <AlertDescription>{error.message}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button
            disabled={
              pending || !selected.size || catalog.pending || !!catalog.error
            }
            onClick={submit}
          >
            {pending ? "导入中…" : "确认导入"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
