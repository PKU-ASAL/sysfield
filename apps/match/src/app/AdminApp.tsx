import { notify } from "../lib/notify";
import { useAuthSession } from "../features/auth/session";
import { LocalPasswordDialog } from "../features/auth/local-password-dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { useEffect, useState } from "react";
import { Collapsible } from "@base-ui/react/collapsible";
import {
  Link,
  NavLink,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
} from "react-router-dom";
import {
  Activity,
  Trophy,
  Users,
  Layers,
  BookOpen,
  LayoutDashboard,
  ChevronsUpDown,
  Check,
  Plus,
  ArrowLeft,
  Swords,
  ChevronRight,
  Languages,
  LogOut,
} from "lucide-react";
import { adminApi } from "../lib/api";
import type { CampaignList } from "../types";
import { CAMPAIGN_STATE } from "../lib/format";
import { Brand } from "../components/brand";
import { ThemeToggle } from "../components/theme-toggle";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  SidebarGroupLabel,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { NotFound } from "../components/page";
import { ServiceCredentialsPage } from "../features/platform/service-credentials-page";
import { AdminManagementPage } from "../features/platform/admin-management-page";
import { PlatformOverviewPage } from "../features/platform/overview-page";
import { ScenarioListPage } from "../features/platform/scenario-list-page";
import { useResource } from "../hooks/use-resource";
import { CampaignBoundary, campaignUrl } from "../features/campaigns/context";
import { CampaignListPage, ChallengePage } from "../features/campaigns/pages";
import { ParticipantsPage } from "../features/participants/pages";
import { MatchesPage } from "../features/participants/matches-page";
import {
  EnvironmentPage,
  EnvironmentDetail,
} from "../features/environments/pages";
import {
  ScoreboardPage,
  AvailabilityPage,
  LogsPage,
  DashboardEntry,
} from "../features/dashboards/pages";
import BuildView from "../features/campaigns/build";
import AnnouncementsPage from "../features/campaigns/announcements";

const menu = [
  { section: "", label: "概况", icon: LayoutDashboard },
  { section: "challenges", label: "赛题", icon: BookOpen },
  { section: "participants", label: "队伍", icon: Users },
  { section: "matches", label: "对局", icon: Swords },
  { section: "environments", label: "环境", icon: Layers },
  { section: "announcements", label: "公告", icon: BookOpen },
  { section: "logs", label: "日志分析", icon: Activity },
];
const navGroups = [
  {
    label: "赛题与环境",
    icon: Layers,
    sections: ["challenges", "environments", "logs"],
  },
  {
    label: "队伍与对局",
    icon: Users,
    sections: ["participants", "matches"],
  },
];
export default function AdminApp() {
  const auth = useAuthSession();
  if (auth.loading)
    return <Skeleton className="m-6 h-64" aria-label="正在读取登录状态" />;
  const oauthAdmin =
    auth.user?.role === "admin" || auth.user?.role === "super_admin";
  if (auth.user && !oauthAdmin) return <Navigate replace to="/auth/continue" />;
  if (!oauthAdmin)
    return (
      <Navigate
        replace
        to={`/auth/continue?return_to=${encodeURIComponent(window.location.pathname + window.location.search)}`}
      />
    );
  return (
    <SidebarProvider>
      <AdminShell
        logout={async () => {
          if (auth.user) {
            try {
              await auth.logout();
            } catch {
              notify("退出失败，请重试", "error");
              return;
            }
          }
        }}
      />
    </SidebarProvider>
  );
}
function AdminShell({ logout }: { logout: () => void }) {
  const auth = useAuthSession();
  const location = useLocation();
  const navigate = useNavigate();
  const { setOpenMobile, isMobile, openMobile } = useSidebar();
  const match = location.pathname.match(/^\/admin\/campaigns\/([^/]+)/);
  const id = match && match[1] !== "new" ? decodeURIComponent(match[1]) : null;
  const section = location.pathname.split("/")[4] ?? "";
  const campaigns = useResource(
    "admin-campaign-list",
    () => adminApi.get<CampaignList>("/v1/campaigns"),
    15000,
  );
  useEffect(() => {
    setOpenMobile(false);
  }, [location.pathname, setOpenMobile]);
  return (
    <>
      <Sidebar collapsible="icon">
        <SidebarHeader className="p-2">
          <div className="flex min-w-0 items-center gap-1 group-data-[collapsible=icon]:justify-center">
            <div className="min-w-0 flex-1 group-data-[collapsible=icon]:hidden">
              {id ? (
                <CampaignSwitcher
                  id={id}
                  campaigns={campaigns.data?.campaigns ?? []}
                  onChange={(next) =>
                    navigate(
                      campaignUrl(
                        next,
                        menu.some((m) => m.section === section) ? section : "",
                      ),
                    )
                  }
                />
              ) : (
                <Brand subtitle="管理控制台" />
              )}
            </div>
            <SidebarTrigger className="shrink-0" title="折叠或展开侧栏" />
          </div>
        </SidebarHeader>
        <SidebarContent>
          {id ? (
            <SidebarGroup>
              <SidebarGroupLabel>比赛工作区</SidebarGroupLabel>
              <SidebarMenu>
                {menu
                  .filter((m) => m.section === "")
                  .map((m) => (
                    <SidebarMenuItem key={m.section}>
                      <SidebarMenuButton
                        tooltip={m.label}
                        render={
                          <NavLink
                            to={campaignUrl(id, m.section)}
                            end={!m.section}
                          />
                        }
                        isActive={m.section === section}
                      >
                        <m.icon />
                        <span>{m.label}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                {navGroups.map((group) => (
                  <AdminNavGroup
                    key={`${id}:${group.label}`}
                    id={id}
                    section={section}
                    group={group}
                  />
                ))}
                {menu
                  .filter((m) => m.section === "announcements")
                  .map((m) => (
                    <SidebarMenuItem key={m.section}>
                      <SidebarMenuButton
                        tooltip={m.label}
                        render={<NavLink to={campaignUrl(id, m.section)} />}
                        isActive={m.section === section}
                      >
                        <m.icon />
                        <span>{m.label}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
              </SidebarMenu>
            </SidebarGroup>
          ) : (
            <SidebarGroup>
              <SidebarGroupLabel>工作台</SidebarGroupLabel>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    render={<NavLink to="/admin" end />}
                    isActive={location.pathname === "/admin"}
                  >
                    <LayoutDashboard />
                    <span>平台概况</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    render={<NavLink to="/admin/campaigns" />}
                    isActive={location.pathname === "/admin/campaigns"}
                  >
                    <Trophy />
                    <span>比赛列表</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    render={<NavLink to="/admin/scenarios" />}
                    isActive={location.pathname === "/admin/scenarios"}
                  >
                    <BookOpen />
                    <span>赛题列表</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    render={<NavLink to="/admin/service-credentials" />}
                    isActive={
                      location.pathname === "/admin/service-credentials"
                    }
                  >
                    <Users />
                    <span>服务凭据</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                {auth.mode !== "local" && (
                  <SidebarMenuItem>
                    <SidebarMenuButton
                      render={<NavLink to="/admin/users" />}
                      isActive={location.pathname === "/admin/users"}
                    >
                      <Users />
                      <span>用户管理</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                )}
              </SidebarMenu>
            </SidebarGroup>
          )}
        </SidebarContent>
        <SidebarFooter className="p-2">
          {id && (
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  render={<Link to="/admin" />}
                  tooltip="返回整体管理"
                >
                  <ArrowLeft />
                  <span>返回整体管理</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          )}
          <div className="flex items-center gap-1 group-data-[collapsible=icon]:flex-col">
            <ThemeToggle />
            <span
              className="flex size-8 items-center justify-center text-sidebar-foreground/70"
              title="当前语言：简体中文"
              aria-label="当前语言：简体中文"
              role="img"
            >
              <Languages className="size-4" />
            </span>
          </div>
          <div className="group-data-[collapsible=icon]:hidden">
            {(auth.auth_method === "password" || auth.mode === "local") && (
              <LocalPasswordDialog />
            )}
          </div>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton onClick={logout} tooltip="退出登录">
                <LogOut />
                <span>退出登录</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset className="min-w-0 has-[[data-fill-height]]:h-dvh has-[[data-fill-height]]:overflow-y-auto">
        {isMobile && !openMobile && (
          <div className="px-4 pt-2">
            <SidebarTrigger title="打开导航" />
          </div>
        )}
        <main
          id="main-content"
          className="w-full min-w-0 flex-1 p-4 md:px-6 has-[[data-fill-height]]:flex has-[[data-fill-height]]:min-h-0 has-[[data-fill-height]]:flex-col"
        >
          <Routes>
            <Route index element={<PlatformOverviewPage />} />
            <Route path="campaigns" element={<CampaignListPage />} />
            <Route path="scenarios" element={<ScenarioListPage />} />
            <Route
              path="build"
              element={<Navigate replace to="/admin/campaigns/new" />}
            />
            <Route path="campaigns/new" element={<BuildRoute />} />
            <Route
              path="admins"
              element={<Navigate replace to="/admin/users" />}
            />
            <Route path="users" element={<AdminManagementPage />} />
            <Route
              path="service-credentials"
              element={<ServiceCredentialsPage />}
            />
            <Route
              path="sla"
              element={<DashboardEntry kind="availability" />}
            />
            <Route
              path="scoreboard"
              element={<DashboardEntry kind="scoreboard" />}
            />
            <Route path="campaigns/:id" element={<CampaignBoundary />}>
              <Route index element={<ScoreboardPage />} />
              <Route path="overview" element={<Navigate replace to=".." />} />
              <Route path="participants" element={<ParticipantsPage />} />
              <Route path="matches" element={<MatchesPage />} />
              <Route path="challenges" element={<ChallengePage />} />
              <Route path="announcements" element={<AnnouncementsPage />} />
              <Route path="environments" element={<EnvironmentPage />} />
              <Route
                path="environments/:assignmentId"
                element={<EnvironmentDetail />}
              />
              <Route path="scoreboard" element={<ScoreboardPage />} />
              <Route path="logs" element={<LogsPage />} />
              <Route path="availability" element={<AvailabilityPage />} />
              <Route path="*" element={<NotFound />} />
            </Route>
            <Route path="*" element={<NotFound />} />
          </Routes>
        </main>
      </SidebarInset>
    </>
  );
}
function AdminNavGroup({
  id,
  section,
  group,
}: {
  id: string;
  section: string;
  group: (typeof navGroups)[number];
}) {
  const [open, setOpen] = useState(() => group.sections.includes(section));
  const { state, setOpen: setSidebarOpen } = useSidebar();
  useEffect(() => {
    if (group.sections.includes(section)) setOpen(true);
  }, [group, section]);
  return (
    <Collapsible.Root
      open={open}
      onOpenChange={(next) => setOpen(state === "collapsed" ? true : next)}
      render={<SidebarMenuItem />}
    >
      <Collapsible.Trigger
        render={
          <SidebarMenuButton
            tooltip={group.label}
            onClick={() => {
              if (state === "collapsed") setSidebarOpen(true);
            }}
          />
        }
      >
        <group.icon />
        <span>{group.label}</span>
        <ChevronRight
          className={`ml-auto transition-transform ${open ? "rotate-90" : ""}`}
        />
      </Collapsible.Trigger>
      <Collapsible.Panel>
        <SidebarMenuSub>
          {group.sections.map((name) => {
            const item = menu.find((entry) => entry.section === name)!;
            return (
              <SidebarMenuSubItem key={name}>
                <SidebarMenuSubButton
                  render={<NavLink to={campaignUrl(id, name)} />}
                  isActive={section === name}
                >
                  <span>{item.label}</span>
                </SidebarMenuSubButton>
              </SidebarMenuSubItem>
            );
          })}
        </SidebarMenuSub>
      </Collapsible.Panel>
    </Collapsible.Root>
  );
}
function BuildRoute() {
  const navigate = useNavigate();
  return (
    <BuildView
      onDone={(id) => navigate(campaignUrl(id))}
      onBack={() => navigate("/admin")}
    />
  );
}
function CampaignSwitcher({
  id,
  campaigns,
  onChange,
}: {
  id: string;
  campaigns: Array<CampaignList["campaigns"][number]>;
  onChange: (id: string) => void;
}) {
  const { isMobile } = useSidebar();
  const current = campaigns.find((c) => c.id === id);
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size="lg"
                className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
          >
            <div className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-sidebar-primary-foreground">
              <Trophy className="size-4" />
            </div>
            <div className="grid flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">
                {current?.name || id}
              </span>
              <span className="truncate text-xs text-muted-foreground">
                比赛 ·{" "}
                {current
                  ? (CAMPAIGN_STATE[current.state]?.label ?? current.state)
                  : "当前工作区"}
              </span>
            </div>
            <ChevronsUpDown className="ml-auto" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="min-w-56 rounded-lg"
            align="start"
            side={isMobile ? "bottom" : "right"}
            sideOffset={4}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel>切换比赛</DropdownMenuLabel>
              {campaigns.map((c) => (
                <DropdownMenuItem
                  key={c.id}
                  onClick={() => onChange(c.id)}
                  className="gap-2 p-2"
                >
                  <div className="flex size-6 items-center justify-center rounded-md border">
                    <Trophy className="size-3.5" />
                  </div>
                  <div className="min-w-0 flex-1 truncate">
                    {c.name || c.id}
                    <div className="text-xs text-muted-foreground">{c.id}</div>
                  </div>
                  {c.id === id && <Check className="size-4" />}
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem
                render={<Link to="/admin" />}
                className="gap-2 p-2"
              >
                <div className="flex size-6 items-center justify-center rounded-md border">
                  <Plus />
                </div>
                返回所有比赛
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
