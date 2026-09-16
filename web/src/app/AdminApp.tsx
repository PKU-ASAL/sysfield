import EnvironmentResources from "../features/environments/resources";
import { notify } from "../lib/notify";
import { useAuthSession } from "../features/auth/session";
import { Skeleton } from "../components/ui/skeleton";
import { useEffect, useState } from "react";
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
  KeyRound,
  Layers,
  BookOpen,
  LayoutDashboard,
  BarChart3,
  ChevronsUpDown,
  Check,
  Plus,
  ArrowLeft,
} from "lucide-react";
import { adminApi } from "../lib/api";
import type { CampaignList } from "../types";
import { CAMPAIGN_STATE } from "../lib/format";
import { Brand } from "../components/brand";
import { ThemeToggle } from "../components/theme-toggle";
import { Button } from "../components/ui/button";
import { Card, CardHeader, CardTitle, CardDescription, CardContent } from "../components/ui/card";
import { Input } from "../components/ui/input";
import { Table, TableHeader, TableBody, TableRow, TableHead, TableCell } from "../components/ui/table";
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
  SidebarGroupLabel,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from "../components/ui/sidebar";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "../components/ui/breadcrumb";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "../components/ui/dropdown-menu";
import { Failure, NotFound, Page, ResourceState, LinkButton } from "../components/page";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "../components/ui/chart";
import { useResource } from "../hooks/use-resource";
import { CampaignBoundary, campaignUrl } from "../features/campaigns/context";
import {
  CampaignListPage,
  OverviewPage,
  ChallengePage,
} from "../features/campaigns/pages";
import {
  ParticipantsPage,
  ImportPage,
  AccessPage,
} from "../features/participants/pages";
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
import { DataTable, sortableColumn } from "../components/data-table";
import { Badge } from "../components/ui/badge";
import BuildView from "../features/campaigns/build";
import AnnouncementsPage from "../features/campaigns/announcements";

const menu = [
  { section: "", label: "概况", icon: LayoutDashboard },
  { section: "challenges", label: "赛题", icon: BookOpen },
  { section: "participants", label: "队伍", icon: Users },
  { section: "environments", label: "环境", icon: Layers },
  { section: "announcements", label: "公告", icon: BookOpen },
  { section: "logs", label: "日志分析", icon: Activity },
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
  const location = useLocation();
  const navigate = useNavigate();
  const { setOpenMobile } = useSidebar();
  const match = location.pathname.match(/^\/admin\/campaigns\/([^/]+)/);
  const id = match && match[1] !== "new" ? decodeURIComponent(match[1]) : null;
  const section = location.pathname.split("/")[4] ?? "";
  const campaigns = useResource(
    "admin-campaign-list",
    () => adminApi.get<CampaignList>("/v1/campaigns"),
    15000,
  );
  const selected = campaigns.data?.campaigns.find((c) => c.id === id);
  useEffect(() => {
    setOpenMobile(false);
  }, [location.pathname, setOpenMobile]);
  const label = id
    ? (menu.find((m) => m.section === section)?.label ?? "详情")
    : location.pathname.includes("new") || location.pathname.endsWith("build")
      ? "新建比赛"
      : location.pathname.endsWith("sla")
        ? "服务状态"
        : location.pathname.endsWith("scoreboard")
          ? "比赛榜单"
          : "比赛";
  return (
    <>
      <Sidebar>
        <SidebarHeader className="gap-2 p-2">
          {!id && <Brand subtitle="管理控制台" />}
          {id && (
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
          )}
        </SidebarHeader>
        <SidebarContent>
          {id ? (
            <SidebarGroup>
              <SidebarGroupLabel>比赛工作区</SidebarGroupLabel>
              <SidebarMenu>
                {menu.map((m) => (
                  <SidebarMenuItem key={m.section}>
                    <SidebarMenuButton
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
                    <Trophy />
                    <span>平台概况</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem><SidebarMenuButton render={<NavLink to="/admin/campaigns" />} isActive={location.pathname === "/admin/campaigns"}><Trophy /><span>比赛列表</span></SidebarMenuButton></SidebarMenuItem>
                <SidebarMenuItem><SidebarMenuButton render={<NavLink to="/admin/users" />} isActive={location.pathname === "/admin/users"}><Users /><span>用户管理</span></SidebarMenuButton></SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroup>
          )}
        </SidebarContent>
        <SidebarFooter className="p-4">
          {id && (
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton render={<Link to="/admin" />}>
                  <ArrowLeft />
                  <span>返回整体管理</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          )}
          <div className="mb-2 text-xs text-muted-foreground">当前管理员</div>
          <Button variant="outline" onClick={logout}>
            退出登录
          </Button>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset className="min-w-0">
        <header className="flex min-h-12 min-w-0 shrink-0 items-center gap-2 border-b px-4 md:px-6">
          <SidebarTrigger className="-ml-1" />
          <Breadcrumb className="min-w-0">
            <BreadcrumbList className="flex-nowrap">
              <BreadcrumbItem className="hidden md:block">
                <BreadcrumbLink render={<Link to="/admin" />}>
                  比赛
                </BreadcrumbLink>
              </BreadcrumbItem>
              {id && (
                <>
                  <BreadcrumbSeparator />
                  <BreadcrumbItem className="hidden min-w-0 sm:flex">
                    <BreadcrumbLink
                      className="truncate"
                      render={<Link to={campaignUrl(id)} />}
                    >
                      {selected?.name || id}
                    </BreadcrumbLink>
                  </BreadcrumbItem>
                </>
              )}
              <BreadcrumbSeparator className="hidden sm:block" />
              <BreadcrumbItem>
                <BreadcrumbPage>{label}</BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
          <div className="ml-auto">
            <ThemeToggle />
          </div>
        </header>
        <main id="main-content" className="w-full min-w-0 flex-1 p-4 md:px-6">
          <Routes>
            <Route index element={<PlatformDashboard />} />
            <Route path="campaigns" element={<CampaignListPage />} />
            <Route
              path="build"
              element={<Navigate replace to="/admin/campaigns/new" />}
            />
            <Route path="campaigns/new" element={<BuildRoute />} />
            <Route path="admins" element={<Navigate replace to="/admin/users" />} />
            <Route path="users" element={<AdminManagementPage />} />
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
              <Route path="participants" element={<ParticipantsWorkspace />} />
              <Route path="participants/import" element={<ImportPage />} />
              <Route path="access" element={<AccessPage />} />
              <Route path="challenges" element={<ChallengePage />} />
              <Route path="announcements" element={<AnnouncementsPage />} />
              <Route path="environments" element={<EnvironmentWorkspace />} />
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
interface AdminRow { student_id: string; status: string; created_at: string }
function AdminManagementPage() {
 const auth = useAuthSession();
 return auth.user?.role === "super_admin" ? <AdminManagementContent /> : <Page title="用户管理" description="管理员授权由超级管理员维护。"><p className="text-sm text-muted-foreground">当前账号可以管理比赛，不能邀请或撤销管理员。</p></Page>;
}
function AdminManagementContent() {
 const admins = useResource("platform-admins", () => adminApi.get<{admins: AdminRow[]}>("/v1/platform/admins"));
 const [studentID,setStudentID] = useState("");
 const [error,setError] = useState<Error>();
 const [pending,setPending] = useState(false);
 async function invite() {
  setPending(true);setError(undefined);
  try { await adminApi.post("/v1/platform/admins",{student_id:studentID.trim()});setStudentID("");admins.refresh(); }
  catch(e){setError(e instanceof Error?e:new Error(String(e)));}finally{setPending(false);}
 }
 return <Page title="用户管理" description="通过学号邀请管理员；对方使用学校统一认证登录。">
  <Card><CardHeader><CardTitle>邀请管理员</CardTitle><CardDescription>普通管理员可以管理比赛，不能授权其他管理员。</CardDescription></CardHeader><CardContent>
   <form className="flex max-w-lg items-end gap-2" onSubmit={e=>{e.preventDefault();void invite();}}><div className="flex flex-1 flex-col gap-2"><label htmlFor="admin-student-id" className="text-sm font-medium">学号</label><Input id="admin-student-id" value={studentID} onChange={e=>setStudentID(e.target.value)} required disabled={pending}/></div><Button type="submit" disabled={pending||!studentID.trim()}>{pending?"邀请中…":"邀请"}</Button></form>
  </CardContent></Card>{error&&<Failure error={error}/>}
  <ResourceState resource={admins}><DataTable<AdminRow, unknown> data={admins.data?.admins??[]} filters={[{id:"student_id",label:"学号",placeholder:"搜索学号"}]} emptyTitle="暂无管理员邀请" columns={[
   {accessorKey:"student_id",header:sortableColumn<AdminRow>("学号"),cell:({row})=><span className="font-mono">{row.original.student_id}</span>},
   {accessorKey:"status",header:"状态",cell:({row})=><Badge variant="secondary">{{pending:"待接受",accepted:"已接受",revoked:"已撤销"}[row.original.status]??row.original.status}</Badge>},
   {accessorKey:"created_at",header:"邀请时间",cell:({row})=>new Date(row.original.created_at).toLocaleString("zh-CN")},
   {id:"actions",header:"操作",cell:({row})=><Button size="sm" variant="outline" disabled={pending||row.original.status==="revoked"} onClick={async()=>{setPending(true);setError(undefined);try{await adminApi.del(`/v1/platform/admins/${encodeURIComponent(row.original.student_id)}`);admins.refresh();}catch(e){setError(e instanceof Error?e:new Error(String(e)));}finally{setPending(false);}}}>撤销</Button>}
  ]}/></ResourceState>
 </Page>;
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
function PlatformDashboard() {
 const metrics = useResource("platform-resources", () => adminApi.get<Record<string, number|null>>("/v1/platform/resources"),30000);
  const campaigns = useResource("platform-dashboard-campaigns", () => adminApi.get<CampaignList>("/v1/campaigns"));
  const rows = campaigns.data?.campaigns ?? [];
  const counts = { total: rows.length, open: rows.filter(c => c.state === "open").length, archived: rows.filter(c => c.state === "archived").length };
  const config: ChartConfig = { count: { label: "比赛数量", color: "var(--chart-1)" } };
  const chartData = [{ state: "进行中", count: counts.open }, { state: "已归档", count: counts.archived }, { state: "其他", count: counts.total - counts.open - counts.archived }];
  return <div className="flex flex-col gap-6"><div><h1 className="text-2xl font-semibold tracking-tight">平台概况</h1><p className="mt-1 text-sm text-muted-foreground">比赛平台运行摘要与管理入口。</p></div><EnvironmentResources /><ResourceState resource={metrics}><div className="grid gap-4 sm:grid-cols-3">{[["CPU 使用率","cpu_percent"],["内存使用率","memory_percent"],["整体 SLA · 最近 1 小时","sla_percent"]].map(([label,key])=><Card key={key}><CardHeader><CardDescription>{label}</CardDescription></CardHeader><CardContent><strong className="text-2xl tabular-nums">{metrics.data?.[key] == null ? "暂无采样" : `${metrics.data[key]!.toFixed(1)}%`}</strong><p className="mt-2 text-xs text-muted-foreground">{key === "sla_percent" ? "服务探测可用率" : "节点指标 · 需要 Node Exporter"}</p></CardContent></Card>)}</div></ResourceState><ResourceState resource={campaigns}><div className="grid gap-4 sm:grid-cols-3">{[["比赛总数",counts.total],["进行中",counts.open],["已归档",counts.archived]].map(([label,value])=><Card key={label} size="sm"><CardHeader><CardDescription>{label}</CardDescription></CardHeader><CardContent><strong className="text-3xl tabular-nums">{value}</strong></CardContent></Card>)}</div><Card><CardHeader><CardTitle>比赛状态分布</CardTitle><CardDescription>平台当前比赛生命周期状态。</CardDescription></CardHeader><CardContent><ChartContainer config={config} className="h-56 w-full"><BarChart data={chartData} accessibilityLayer><CartesianGrid vertical={false}/><XAxis dataKey="state" tickLine={false} axisLine={false}/><YAxis allowDecimals={false}/><ChartTooltip content={<ChartTooltipContent/>}/><Bar dataKey="count" fill="var(--color-count)" radius={4}/></BarChart></ChartContainer></CardContent></Card></ResourceState><Card><CardHeader><CardTitle>比赛管理</CardTitle><CardDescription>进入比赛配置、队伍、环境和日志工作区。</CardDescription></CardHeader><CardContent><LinkButton to="/admin/campaigns" variant="outline">查看全部比赛</LinkButton></CardContent></Card></div>;
}

function ParticipantsWorkspace() {
  return <ParticipantsPage />;
}
function EnvironmentWorkspace() {
  return <EnvironmentPage />;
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
