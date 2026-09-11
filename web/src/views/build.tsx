import { useEffect, useState, type FormEvent } from "react";
import { adminApi as api } from "../lib/api";
import type { BuildCampaignRequest, BuildCampaignResult, ScenarioList } from "../lib/types";
import { shortRev, toISO, toLocalInputValue } from "../lib/format";
import { cn } from "../lib/utils";
import { useToast } from "../components/toast";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import { Select } from "../components/ui/select";

export default function BuildView({ onDone }: { onDone: () => void }) {
  const toast = useToast();
  const [scenarios, setScenarios] = useState<ScenarioList["scenarios"]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [campaignId, setCampaignId] = useState("");
  const [name, setName] = useState("");
  const [disclosure, setDisclosure] = useState("low");
  const [maxTeams, setMaxTeams] = useState(10);
  const [windowOpen, setWindowOpen] = useState(() => toLocalInputValue(new Date(Date.now() + 5 * 60 * 1000)));
  const [windowClose, setWindowClose] = useState(() => toLocalInputValue(new Date(Date.now() + 3 * 60 * 60 * 1000)));
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    api
      .get<ScenarioList>("/v1/scenarios")
      .then((d) => setScenarios(d.scenarios || []))
      .catch((e) => toast(e instanceof Error ? e.message : String(e), "error"));
  }, []);

  function toggle(revisionId: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(revisionId)) next.delete(revisionId);
      else next.add(revisionId);
      return next;
    });
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    const chosen = scenarios
      .filter((s) => selected.has(s.revision_id))
      .map((s) => ({ revision_id: s.revision_id, display_name: s.name || s.revision_id }));

    if (chosen.length === 0) {
      toast("请至少勾选一个赛题", "error");
      return;
    }

    const body: BuildCampaignRequest = {
      campaign_id: campaignId.trim(),
      name: name.trim(),
      disclosure,
      max_teams: maxTeams,
      scenarios: chosen,
      window_open_at: toISO(windowOpen),
      window_close_at: toISO(windowClose),
    };

    setSubmitting(true);
    try {
      const res = await api.post<BuildCampaignResult>("/v1/campaigns", body);
      toast(`建赛成功：${res.campaign_id}`);
      onDone();
    } catch (e) {
      toast(`建赛失败: ${e instanceof Error ? e.message : String(e)}`, "error");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between space-y-0">
        <CardTitle>新建比赛</CardTitle>
        <Button size="sm" variant="outline" onClick={onDone}>
          返回列表
        </Button>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="f-campaign-id">campaign_id</Label>
            <Input id="f-campaign-id" value={campaignId} onChange={(e) => setCampaignId(e.target.value)} placeholder="如 l1、medium" required />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="f-name">名称</Label>
            <Input id="f-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="如 L1 联测" required />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="f-disclosure">披露档位</Label>
            <Select id="f-disclosure" value={disclosure} onChange={(e) => setDisclosure(e.target.value)}>
              <option value="low">low — 几乎不给提示</option>
              <option value="mid">mid — 中档提示</option>
              <option value="high">high — 详细提示</option>
            </Select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="f-open">开赛时间</Label>
            <Input id="f-open" type="datetime-local" value={windowOpen} onChange={(e) => setWindowOpen(e.target.value)} required />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="f-close">结束时间</Label>
            <Input id="f-close" type="datetime-local" value={windowClose} onChange={(e) => setWindowClose(e.target.value)} required />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="f-max-teams">队伍上限</Label>
            <Input id="f-max-teams" type="number" min={0} value={maxTeams} onChange={(e) => setMaxTeams(parseInt(e.target.value) || 0)} />
          </div>

          <div className="space-y-1.5 sm:col-span-2">
            <Label>赛题（勾选至少一个）</Label>
            <div className="grid max-h-64 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-2">
              {scenarios.map((s) => (
                <label
                  key={s.revision_id}
                  className={cn(
                    "flex cursor-pointer items-start gap-2 rounded-md border p-3 text-sm transition-colors",
                    selected.has(s.revision_id) ? "border-primary bg-accent" : "hover:bg-accent/50",
                  )}
                >
                  <input
                    type="checkbox"
                    className="mt-0.5 accent-primary"
                    checked={selected.has(s.revision_id)}
                    onChange={() => toggle(s.revision_id)}
                  />
                  <span>
                    <span className="font-medium">{s.name || s.revision_id}</span>
                    {s.difficulty && <span className="text-xs text-muted-foreground"> · {s.difficulty}</span>}
                    <span className="block font-mono text-xs text-muted-foreground" title={s.revision_id}>
                      {shortRev(s.revision_id)}
                    </span>
                  </span>
                </label>
              ))}
              {scenarios.length === 0 && (
                <p className="text-sm text-muted-foreground sm:col-span-2">没有已发布的赛题，先用脚本发布 scenario。</p>
              )}
            </div>
          </div>

          <div className="sm:col-span-2">
            <Button type="submit" disabled={submitting}>
              {submitting ? "提交中…" : "建赛"}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
