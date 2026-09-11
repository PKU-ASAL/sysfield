import { useEffect, useState } from "react";
import { adminApi as api } from "../lib/api";
import type { CampaignList, SlaResult, SlaService } from "../lib/types";
import { useToast } from "../components/toast";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Select } from "../components/ui/select";
import { StatusDot } from "../components/status-dot";
import { UptimeBar } from "../components/uptime-bar";

export default function SlaView() {
  const toast = useToast();
  const [campaigns, setCampaigns] = useState<CampaignList["campaigns"]>([]);
  const [campaignId, setCampaignId] = useState("");
  const [window, setWindow] = useState("1h");
  const [data, setData] = useState<SlaResult | null>(null);

  async function loadCampaigns() {
    try {
      const d = await api.get<CampaignList>("/v1/campaigns");
      const cs = d.campaigns || [];
      setCampaigns(cs);
      if (cs.length > 0) setCampaignId((prev) => prev || cs[0].id);
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    }
  }

  async function load() {
    if (!campaignId) return;
    try {
      setData(
        await api.get<SlaResult>(
          `/v1/sla?campaign_id=${encodeURIComponent(campaignId)}&window=${encodeURIComponent(window)}`,
        ),
      );
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    }
  }

  useEffect(() => {
    loadCampaigns();
  }, []);

  useEffect(() => {
    load();
    const t = setInterval(load, 30000);
    return () => clearInterval(t);
  }, [campaignId, window]);

  let svcCount = 0;
  let upCount = 0;
  let downCount = 0;
  for (const env of data?.environments ?? []) {
    for (const s of env.services) {
      svcCount++;
      if (s.segments.length === 0) continue;
      if (s.segments[s.segments.length - 1].up) upCount++;
      else downCount++;
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between space-y-0">
        <CardTitle>服务可用性（SLA）</CardTitle>
        <div className="flex items-center gap-2">
          <Select value={campaignId} onChange={(e) => setCampaignId(e.target.value)} className="w-56">
            {campaigns.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name || c.id}
              </option>
            ))}
          </Select>
          <Select value={window} onChange={(e) => setWindow(e.target.value)} className="w-28">
            <option value="1h">1 小时</option>
            <option value="6h">6 小时</option>
            <option value="24h">24 小时</option>
          </Select>
          <Button size="sm" variant="outline" onClick={load}>
            刷新
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {data && (
          <div className="mb-4 flex flex-wrap gap-6 text-sm text-muted-foreground">
            <span>
              <b className="text-base font-bold text-foreground">{data.environments.length}</b> 环境
            </span>
            <span>
              <b className="text-base font-bold text-foreground">{svcCount}</b> 服务
            </span>
            <span>
              <b className="text-base font-bold text-ok">{upCount}</b> 正常
            </span>
            <span>
              <b className="text-base font-bold text-bad">{downCount}</b> 异常
            </span>
          </div>
        )}
        {!data && <div className="py-8 text-center text-muted-foreground">选择一场比赛查看。</div>}
        {data && data.environments.length === 0 && (
          <div className="py-8 text-center text-muted-foreground">该比赛暂无环境或 SLA 数据。</div>
        )}
        <div className="space-y-4">
          {(data?.environments ?? []).map((env) => (
            <div key={env.topology} className="rounded-lg border p-4">
              <div className="mb-3 flex flex-wrap items-baseline gap-2">
                <span className="font-semibold">{env.team_id || env.topology}</span>
                <span className="font-mono text-xs text-muted-foreground">{env.topology}</span>
              </div>
              <div className="space-y-2.5">
                {env.services.map((s) => (
                  <ServiceRow key={s.service} s={s} />
                ))}
              </div>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

function ServiceRow({ s }: { s: SlaService }) {
  const segs = s.segments;
  const lastUp = segs.length ? segs[segs.length - 1].up : null;
  const status = lastUp == null ? "unknown" : lastUp ? "up" : "down";
  const pct = segs.length === 0 ? null : (s.uptime * 100).toFixed(1);
  const pctClass =
    pct == null ? "text-muted-foreground" : s.uptime >= 0.999 ? "text-ok" : s.uptime > 0 ? "text-warn" : "text-bad";

  return (
    <div className="grid grid-cols-[180px_1fr_56px] items-center gap-3">
      <div className="flex min-w-0 items-center gap-2">
        <StatusDot status={status} />
        <span className="truncate font-medium">{s.service}</span>
        {s.node && <span className="font-mono text-xs text-muted-foreground">{s.node}</span>}
      </div>
      <UptimeBar segments={segs} />
      <div className={`text-right text-sm font-semibold tabular-nums ${pctClass}`}>
        {pct == null ? "—" : `${pct}%`}
      </div>
    </div>
  );
}
