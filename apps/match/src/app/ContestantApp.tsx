import { LocalPasswordDialog } from "../features/auth/local-password-dialog";
import { ContestantAnnouncements } from "../features/contestant/announcements";
import { notify } from "../lib/notify";
import { useAuthSession } from "../features/auth/session";
import { Skeleton } from "@/components/ui/skeleton";

import {
  Link,
  Navigate,
  NavLink,
  Route,
  Routes,
  useLocation,
} from "react-router-dom";
import { BookOpen, Trophy, Activity, Bell, Package } from "lucide-react";
import { Brand } from "../components/brand";
import { ThemeToggle } from "../components/theme-toggle";
import { Button } from "@/components/ui/button";
import { ResourceState, Page, LinkButton, NotFound } from "../components/page";
import { useResource } from "../hooks/use-resource";
import { api } from "../lib/api";
import type { ContestantMe } from "../types";
import {
  ContestantChallenges,
  ContestantTask,
} from "../features/contestant/pages";
import { BlueObservationRoute } from "../features/contestant/observations";
import { ContestantPortalPackage } from "../features/contestant/portal-package";
import { ScoreboardView, SlaView } from "../components/dashboard-views";

export default function ContestantApp() {
  const auth = useAuthSession();
  const location = useLocation();
  const pathCampaign = location.pathname.match(/^\/campaigns\/([^/]+)/)?.[1];
  const targetCampaign = pathCampaign
    ? decodeURIComponent(pathCampaign)
    : new URLSearchParams(location.search).get("campaign");
  const logout = async () => {
    if (auth.user) {
      try {
        await auth.logout();
      } catch {
        notify("退出失败，请重试", "error");
        return;
      }
    }
  };
  if (auth.loading)
    return <Skeleton className="m-6 h-64" aria-label="正在读取登录状态" />;
  if (auth.user?.role === "admin" || auth.user?.role === "super_admin")
    return <Navigate replace to="/admin" />;
  if (
    !auth.user ||
    !auth.selected ||
    (targetCampaign && targetCampaign !== auth.selected.campaign_id)
  )
    return (
      <Navigate
        replace
        to={`/auth/continue?return_to=${encodeURIComponent(window.location.pathname + window.location.search)}`}
      />
    );
  return <ContestantShell key={auth.user?.id} logout={logout} />;
}

function ContestantShell({ logout }: { logout: () => void }) {
  const auth = useAuthSession();
  const identity = useResource(
    `contestant:${auth.user?.id}:${auth.selected?.campaign_id}:${auth.selected?.team_id}`,
    () => api.get<ContestantMe>("/v1/contestant/me"),
    15000,
  );
  const location = useLocation();
  const requestedId = location.pathname.match(/^\/campaigns\/([^/]+)/)?.[1];
  const queryId = new URLSearchParams(location.search).get("campaign");
  const target = requestedId ? decodeURIComponent(requestedId) : queryId;
  const me = identity.data;
  const hasRedSeat =
    me?.assignments.some((assignment) => assignment.seat_role === "red") ??
    false;
  const base = me ? `/campaigns/${encodeURIComponent(me.campaign_id)}` : "";
  const mismatch = me && target && target !== me.campaign_id;
  return (
    <div className="min-h-dvh">
      <header className="border-b bg-card">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-4 px-4 py-3 md:px-8">
          <Brand subtitle="选手门户" />
          {me && (
            <nav
              aria-label="选手导航"
              className="order-last flex w-full min-w-0 gap-2 overflow-x-auto sm:order-none sm:w-auto"
            >
              {[
                { path: "announcements", label: "公告", icon: Bell },
                { path: "challenges", label: "我的对局", icon: BookOpen },
                { path: "scoreboard", label: "排行榜", icon: Trophy },
                ...(hasRedSeat
                  ? [
                      {
                        path: "availability",
                        label: "服务状态",
                        icon: Activity,
                      },
                      {
                        path: "portal",
                        label: "平台使用 SKILL",
                        icon: Package,
                      },
                    ]
                  : []),
              ].map((item) => (
                <Button
                  key={item.path}
                  variant={
                    location.pathname.includes(`/${item.path}`)
                      ? "secondary"
                      : "ghost"
                  }
                  nativeButton={false}
                  role="link"
                  render={<NavLink to={`${base}/${item.path}`} />}
                >
                  <item.icon data-icon="inline-start" />
                  {item.label}
                </Button>
              ))}
            </nav>
          )}
          <div className="ml-auto flex items-center gap-2">
            <span className="hidden text-sm text-muted-foreground md:block">
              {me?.name}
            </span>
            {auth.user && (
              <Button
                variant="ghost"
                nativeButton={false}
                role="link"
                render={<Link to="/auth/continue?choose=1" />}
              >
                切换比赛
              </Button>
            )}
            {auth.auth_method === "password" && <LocalPasswordDialog />}
            <ThemeToggle />
            <Button variant="outline" onClick={logout}>
              退出登录
            </Button>
          </div>
        </div>
      </header>
      <main id="main-content" className="mx-auto max-w-7xl p-4 md:p-8">
        <ResourceState resource={identity}>
          {me &&
            (mismatch ? (
              <Page
                title="当前身份不属于这场比赛"
                description="请使用对应比赛的凭证，或返回已登录的比赛。"
                actions={
                  <LinkButton to={`${base}/challenges`}>
                    返回我的比赛
                  </LinkButton>
                }
              >
                <Button variant="outline" onClick={logout}>
                  重新登录
                </Button>
              </Page>
            ) : (
              <Routes>
                <Route
                  path="campaigns/:id/announcements"
                  element={
                    <ContestantAnnouncements campaignId={me.campaign_id} />
                  }
                />
                <Route
                  path="/"
                  element={<Navigate replace to={`${base}/challenges`} />}
                />
                <Route
                  path="campaigns/:id"
                  element={<Navigate replace to="challenges" />}
                />
                <Route
                  path="campaigns/:id/challenges"
                  element={<ContestantChallenges me={me} />}
                />
                <Route
                  path="campaigns/:id/challenges/:assignmentId"
                  element={
                    <ContestantTask me={me} refresh={identity.refresh} />
                  }
                />
                <Route
                  path="campaigns/:id/observations/:assignmentId"
                  element={<BlueObservationRoute me={me} />}
                />
                <Route
                  path="campaigns/:id/scoreboard"
                  element={
                    <Page
                      title="排行榜"
                      description="本场比赛的队伍成绩与趋势。"
                    >
                      <ScoreboardView
                        contestant
                        interactive
                        campaignId={me.campaign_id}
                      />
                    </Page>
                  }
                />
                <Route
                  path="campaigns/:id/portal"
                  element={
                    hasRedSeat ? (
                      <ContestantPortalPackage me={me} />
                    ) : (
                      <Navigate replace to={`${base}/challenges`} />
                    )
                  }
                />
                <Route
                  path="campaigns/:id/availability"
                  element={
                    hasRedSeat ? (
                      <Page
                        title="我的服务状态"
                        description="当前队伍的服务采样与可用性。"
                      >
                        <SlaView contestant campaignId={me.campaign_id} />
                      </Page>
                    ) : (
                      <Navigate replace to={`${base}/challenges`} />
                    )
                  }
                />
                <Route
                  path="*"
                  element={<NotFound to={`${base}/challenges`} />}
                />
              </Routes>
            ))}
        </ResourceState>
      </main>
    </div>
  );
}
