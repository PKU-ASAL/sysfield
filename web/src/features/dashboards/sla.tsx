import { useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import type { CampaignList, SlaEnvironment, SlaResult } from "../../types";
import { ToggleGroup, ToggleGroupItem } from "../../components/ui/toggle-group";
import { Blank, Choice, Refresh, ResourceState } from "../../components/page";
import { useResource } from "../../hooks/use-resource";
import { SlaKumaDetail } from "../../components/sla-kuma-detail";

const windows = [
  { value: "1h", label: "1 小时" },
  { value: "6h", label: "6 小时" },
  { value: "24h", label: "24 小时" },
];
function Toolbar({
  value,
  onChange,
  selector,
  refresh,
}: {
  value: string;
  onChange: (value: string) => void;
  selector?: React.ReactNode;
  refresh: { pending: boolean; updated?: number; refresh: () => void };
}) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      {selector}
      <ToggleGroup
        aria-label="采样时间范围"
        variant="outline"
        spacing={0}
        value={[value]}
        onValueChange={(v) => v[0] && onChange(String(v[0]))}
      >
        {windows.map((w) => (
          <ToggleGroupItem key={w.value} value={w.value}>
            {w.label}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      <div className="ml-auto">
        <Refresh resource={refresh} />
      </div>
    </div>
  );
}
export default function SlaView({
  campaignId,
  contestant,
}: {
  campaignId?: string;
  contestant?: boolean;
}) {
  return campaignId ? (
    <Availability campaignId={campaignId} contestant={contestant} />
  ) : (
    <GlobalAvailability />
  );
}
function GlobalAvailability() {
  const [params, setParams] = useSearchParams();
  const requested = params.get("window") ?? "1h";
  const time = windows.some((w) => w.value === requested) ? requested : "1h";
  const selected = params.get("campaign") ?? "";
  const campaigns = useResource("sla-campaigns", () =>
    api.get<CampaignList>("/v1/campaigns"),
  );
  const ids = campaigns.data?.campaigns.map((c) => c.id) ?? [];
  const queriedIds = selected ? [] : ids;
  const all = useResource(
    `sla-global:${queriedIds.join(",")}:${time}`,
    async () =>
      Promise.all(
        queriedIds.map(async (id) => ({
          id,
          result: await api.get<SlaResult>(
            `/v1/sla?campaign_id=${encodeURIComponent(id)}&window=${time}`,
          ),
        })),
      ),
  );
  const environments: SlaEnvironment[] = (all.data ?? []).flatMap(
    ({ id, result }) =>
      result.environments.map((e) => ({
        ...e,
        team_id: `${campaigns.data?.campaigns.find((c) => c.id === id)?.name ?? id} · ${e.team_id || "未命名队伍"}`,
      })),
  );
  const setWindow = (v: string) =>
    setParams((p) => {
      const n = new URLSearchParams(p);
      n.set("window", v);
      return n;
    });
  const selector = (
    <Choice
      label="查看比赛"
      value={selected}
      onChange={(v) =>
        setParams((p) => {
          const n = new URLSearchParams(p);
          if (v) n.set("campaign", v);
          else n.delete("campaign");
          return n;
        })
      }
      options={[
        { value: "", label: "所有比赛" },
        ...ids.map((id) => ({
          value: id,
          label: campaigns.data?.campaigns.find((c) => c.id === id)?.name || id,
        })),
      ]}
    />
  );
  return (
    <ResourceState resource={campaigns}>
      {!ids.length ? (
        <Blank
          title="还没有比赛"
          description="创建比赛后，可在这里查看所有环境的服务状态。"
        />
      ) : (
        <ResourceState resource={all}>
          <div className="flex min-w-0 flex-col gap-4">
            {selected ? (
              <Availability campaignId={selected} selector={selector} />
            ) : (
              <>
                <Toolbar
                  value={time}
                  onChange={setWindow}
                  selector={selector}
                  refresh={all}
                />
                <div className="flex flex-col gap-4">
                  {environments.length ? (
                    environments.map((environment) => (
                      <SlaKumaDetail
                        key={`${environment.team_id}:${environment.topology}`}
                        environment={environment}
                        windowSeconds={
                          all.data?.[0]?.result.window_seconds ?? 3600
                        }
                      />
                    ))
                  ) : (
                    <Blank
                      title="暂无环境 SLA 数据"
                      description="环境开始上报检查后，将在这里显示 Kuma 风格状态卡片。"
                    />
                  )}
                </div>
              </>
            )}
          </div>
        </ResourceState>
      )}
    </ResourceState>
  );
}
function Availability({
  campaignId,
  selector,
  contestant,
}: {
  campaignId: string;
  selector?: React.ReactNode;
  contestant?: boolean;
}) {
  const [params, setParams] = useSearchParams();
  const requested = params.get("window") ?? "1h";
  const time = windows.some((w) => w.value === requested) ? requested : "1h";
  const resource = useResource(
    `sla:${contestant ? "contestant" : "admin"}:${campaignId}:${time}`,
    () =>
      contestant
        ? api.get<SlaResult>(`/v1/contestant/sla?window=${time}`)
        : api.get<SlaResult>(
            `/v1/sla?campaign_id=${encodeURIComponent(campaignId)}&window=${time}`,
          ),
    30000,
  );
  const setWindow = (v: string) =>
    setParams((p) => {
      const n = new URLSearchParams(p);
      n.set("window", v);
      return n;
    });
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Toolbar
        value={time}
        onChange={setWindow}
        selector={selector}
        refresh={resource}
      />
      <ResourceState resource={resource}>
        {resource.data?.environments.length ? (
          <div className="flex flex-col gap-4">
            {resource.data.environments.map((e) => (
              <SlaKumaDetail
                key={e.topology}
                environment={e}
                windowSeconds={resource.data?.window_seconds ?? 3600}
              />
            ))}
          </div>
        ) : (
          <Blank
            title="该比赛暂无环境或 SLA 数据"
            description="环境开始上报采样后，将显示可用性与服务历史。"
          />
        )}
      </ResourceState>
    </div>
  );
}
