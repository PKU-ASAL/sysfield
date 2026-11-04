import { useTranslation } from "../../i18n/locale";
import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@sysfield/ui/empty";
// Public announcements are independent of authenticated competition membership.
export function PublicCampaigns() {
  const { locale } = useTranslation();
  const english = locale === "en";
  return (
    <Empty className="portal-signin">
      <EmptyHeader>
        <EmptyTitle>GeekGame 2026</EmptyTitle>
        <EmptyDescription>
          {english
            ? "Stage 2 · Human–AI collaborative penetration testing"
            : "第二阶段 · 人机协同智能渗透竞赛"}
          <br />
          <time dateTime="2026-11-22">2026.11.22</time> –{" "}
          <time dateTime="2026-11-28">11.28</time>
        </EmptyDescription>
        <a
          className="competition-text-link"
          href={(english ? "/en" : "") + "/competitions/geekgame-2026"}
        >
          {english ? "Event information" : "查看赛事介绍"}
        </a>
      </EmptyHeader>
    </Empty>
  );
}
