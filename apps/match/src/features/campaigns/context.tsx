import { createContext, useContext } from "react";
import { Outlet, useParams } from "react-router-dom";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { ResourceState } from "../../components/page";
import type { CampaignDetail } from "../../types";
interface CampaignContext {
  campaign: CampaignDetail;
  refresh: () => void;
  refreshing: boolean;
  error?: Error;
}
const Context = createContext<CampaignContext | null>(null);
export function useOptionalCampaign() {
  return useContext(Context);
}
export function useCampaign() {
  const context = useOptionalCampaign();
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
          value={{
            campaign: resource.data,
            refresh: resource.refresh,
            refreshing: resource.refreshing,
            error: resource.error,
          }}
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
