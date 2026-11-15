import { useState } from "react";
import { adminApi } from "../../lib/api";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";

export function OpenCampaignDialog({
  id,
  name,
  onClose,
  onOpened,
}: {
  id: string;
  name: string;
  onClose: () => void;
  onOpened: () => void;
}) {
  const [mode, setMode] = useState("locked_exponential");
  const [minimum, setMinimum] = useState(90);
  const [halfLife, setHalfLife] = useState(5);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  async function submit() {
    setPending(true);
    setError("");
    try {
      await adminApi.post(`/v1/campaigns/${encodeURIComponent(id)}/open`, {
        scoring_policy:
          mode === "fixed"
            ? { mode: "fixed", minimum_percent: 0, half_life_teams: 0 }
            : { mode, minimum_percent: minimum, half_life_teams: halfLife },
      });
      onOpened();
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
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
      <DialogContent>
        <DialogHeader>
          <DialogTitle>开始 {name}？</DialogTitle>
          <DialogDescription>
            开赛时冻结计分策略，之后不能修改。动态奖励在首次解出时锁定，重复提交不重复计分。
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
          className="flex flex-col gap-4"
        >
          <label className="flex flex-col gap-2">
            计分策略
            <select
              aria-label="计分策略"
              value={mode}
              disabled={pending}
              onChange={(e) => setMode(e.target.value)}
              className="rounded-md border bg-background p-2"
            >
              <option value="locked_exponential">动态衰减（解出时锁分）</option>
              <option value="fixed">固定分</option>
            </select>
          </label>
          {mode !== "fixed" && (
            <>
              <label className="flex flex-col gap-2">
                最低分比例（%）
                <Input
                  aria-label="最低分比例（%）"
                  type="number"
                  min={0}
                  max={100}
                  step={1}
                  required
                  disabled={pending}
                  value={minimum}
                  onChange={(e) => setMinimum(Number(e.target.value))}
                />
              </label>
              <label className="flex flex-col gap-2">
                半衰队伍数
                <Input
                  aria-label="半衰队伍数"
                  type="number"
                  min={1}
                  max={1000000}
                  step={1}
                  required
                  disabled={pending}
                  value={halfLife}
                  onChange={(e) => setHalfLife(Number(e.target.value))}
                />
              </label>
              <p className="text-sm text-muted-foreground">
                每 {halfLife} 支有效解出队伍，使超出基础分 {minimum}%
                的部分减半；最终得分四舍五入。
              </p>
            </>
          )}
          {error && <p role="alert">{error}</p>}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={pending}
              onClick={onClose}
            >
              取消
            </Button>
            <Button type="submit" disabled={pending}>
              确认开赛
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
