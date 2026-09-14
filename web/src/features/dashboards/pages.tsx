import { useParams } from "react-router-dom";
import { ScoreboardView, SlaView } from "../../components/dashboard-views";
import { Page } from "../../components/page";

export function DashboardEntry({
  kind,
}: {
  kind: "scoreboard" | "availability";
}) {
  const { id } = useParams();
  return kind === "scoreboard" ? (
    <Page
      title="比赛榜单"
      description={
        id ? "当前比赛的队伍成绩与得分趋势。" : "查看各场比赛的成绩与趋势。"
      }
    >
      <ScoreboardView campaignId={id} />
    </Page>
  ) : (
    <Page
      title="服务状态"
      description={
        id
          ? "当前比赛的服务采样与可用性，每 30 秒自动更新。"
          : "选择比赛，查看服务采样与可用性。"
      }
    >
      <SlaView campaignId={id} />
    </Page>
  );
}
export function ScoreboardPage() {
  return <DashboardEntry kind="scoreboard" />;
}
export function AvailabilityPage() {
  return <DashboardEntry kind="availability" />;
}
