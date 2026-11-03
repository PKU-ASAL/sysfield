import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@sysfield/ui/empty";
// Public announcements are maintained separately from authenticated competition membership.
export function PublicCampaigns() {
  return (
    <Empty className="portal-signin">
      <EmptyHeader>
        <EmptyTitle>比赛安排待公布</EmptyTitle>
        <EmptyDescription>
          受邀参赛者使用主办方分配的账号进入比赛平台。
        </EmptyDescription>
      </EmptyHeader>
    </Empty>
  );
}
