import { createContext, useContext } from "react";
import { Outlet, useParams } from "react-router-dom";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { ResourceState } from "../../components/page";
import type { CampaignDetail } from "../../types";
interface CampaignContext {
  campaign: CampaignDetail;
  refresh: () => void;
}
const Context = createContext<CampaignContext | null>(null);
export function useCampaign() {
  const context = useContext(Context);
  if (!context) throw new Error("Campaign context missing");
  return context;
}
export function CampaignBoundary() {
  const { id = "" } = useParams();
  const resource = useResource(
    `campaign:${id}`,
    () =>
      adminApi.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`),
    15000,
  );
  return (
    <ResourceState resource={resource}>
      {resource.data && (
        <Context.Provider
          value={{ campaign: resource.data, refresh: resource.refresh }}
        >
          <Outlet key={id} />
        </Context.Provider>
      )}
    </ResourceState>
  );
}
export function campaignUrl(id: string, section = "") {
  return `/admin/campaigns/${encodeURIComponent(id)}${section ? "/" + section : ""}`;
}
