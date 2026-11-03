import { api } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { Page, ResourceState, Refresh } from "../../components/page";
import {
  AnnouncementList,
  type Announcement,
} from "../campaigns/announcements";
export function ContestantAnnouncements({
  campaignId,
}: {
  campaignId: string;
}) {
  const r = useResource(
    `announcements:${campaignId}`,
    () =>
      api.get<{ announcements: Announcement[] }>(
        `/v1/contestant/campaigns/${encodeURIComponent(campaignId)}/announcements`,
      ),
    30000,
  );
  return (
    <Page
      title="比赛公告"
      description="比赛安排与管理员通知，每30秒更新。"
      actions={<Refresh resource={r} />}
    >
      <ResourceState resource={r}>
        <AnnouncementList items={r.data?.announcements ?? []} />
      </ResourceState>
    </Page>
  );
}
