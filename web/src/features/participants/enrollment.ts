import type { CampaignDetail } from "../../types";

export function enrollmentBlockReason(
  campaign: CampaignDetail,
  now: number,
): string | undefined {
  if (campaign.state === "draft" && now < Date.parse(campaign.window_close_at))
    return "比赛尚未确认，暂不能添加队伍";
  if (
    !["committed", "open"].includes(campaign.state) ||
    !(now < Date.parse(campaign.window_close_at))
  )
    return "比赛报名已结束，不能添加队伍";
}
