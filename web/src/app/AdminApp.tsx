import { useState, type FormEvent } from "react";
import { Activity, BarChart3, Plus, Trophy, type LucideIcon } from "lucide-react";
import { api } from "../lib/api";
import type { AdminLoginResult } from "../types";
import { clearAdminToken, getAdminToken, setAdminToken } from "../lib/auth";
import { notify } from "../lib/notify";
import { Toaster } from "../components/ui/toast";
import { TooltipProvider } from "../components/ui/tooltip";
import { Brand } from "../components/brand";
import { LoginShell } from "../components/login-shell";
import { ThemeToggle } from "../components/theme-toggle";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Field, FieldGroup, FieldLabel } from "../components/ui/field";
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
  SidebarProvider,
  SidebarTrigger,
} from "../components/ui/sidebar";
import CampaignsView from "../views/campaigns";
import BuildView from "../views/build";
import DetailView from "../views/detail";
import ScoreboardView from "../views/scoreboard";
import SlaView from "../views/sla";

type View = "campaigns" | "build" | "scoreboard" | "sla" | "detail";

const NAV: { id: View; label: string; icon: LucideIcon }[] = [
  { id: "campaigns", label: "比赛", icon: Trophy },
  { id: "build", label: "建赛", icon: Plus },
  { id: "scoreboard", label: "计分", icon: BarChart3 },
  { id: "sla", label: "SLA", icon: Activity },
];

export default function AdminApp() {
  return (
    <Toaster>
      <TooltipProvider>
        <AdminInner />
      </TooltipProvider>
    </Toaster>
  );
}

function AdminInner() {
  const [authed, setAuthed] = useState<boolean>(() => getAdminToken() != null);
  const [view, setView] = useState<View>("campaigns");
  const [detailId, setDetailId] = useState<string | null>(null);

  if (!authed) {
    return <AdminLogin onSuccess={() => setAuthed(true)} />;
  }

  function nav(id: View) {
    setView(id);
    if (id !== "detail") setDetailId(null);
  }

  function openDetail(id: string) {
    setDetailId(id);
    setView("detail");
  }

  const title = NAV.find((n) => n.id === view)?.label ?? "详情";

  return (
    <SidebarProvider>
      <Sidebar>
        <SidebarHeader className="px-4 py-4">
          <Brand subtitle="管理控制台" />
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarMenu>
              {NAV.map((n) => (
                <SidebarMenuItem key={n.id}>
                  <SidebarMenuButton isActive={view === n.id} onClick={() => nav(n.id)} tooltip={n.label}>
                    <n.icon />
                    <span>{n.label}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter>
          <Button
            variant="outline"
            size="sm"
            className="w-full"
            onClick={() => {
              clearAdminToken();
              setAuthed(false);
            }}
          >
            退出登录
          </Button>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset>
        <header className="flex h-12 shrink-0 items-center gap-3 border-b px-4">
          <SidebarTrigger />
          <span className="text-sm font-medium">{title}</span>
          <div className="flex-1" />
          <ThemeToggle />
        </header>
        <main className="flex-1 p-6">
          {view === "campaigns" && <CampaignsView onOpenDetail={openDetail} />}
          {view === "build" && <BuildView onDone={() => nav("campaigns")} />}
          {view === "scoreboard" && <ScoreboardView />}
          {view === "sla" && <SlaView />}
          {view === "detail" && detailId && <DetailView id={detailId} onBack={() => nav("campaigns")} />}
        </main>
      </SidebarInset>
    </SidebarProvider>
  );
}

function AdminLogin({ onSuccess }: { onSuccess: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const res = await api.post<AdminLoginResult>("/v1/auth/admin/login", { username, password });
      setAdminToken(res.token);
      notify("登录成功");
      onSuccess();
    } catch (err) {
      notify(`登录失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  return (
    <LoginShell subtitle="管理控制台" title="管理员登录" description="输入管理员账号密码进入控制台">
      <form onSubmit={submit} className="flex flex-col gap-4">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="a-user">用户名</FieldLabel>
            <Input id="a-user" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
          </Field>
          <Field>
            <FieldLabel htmlFor="a-pass">密码</FieldLabel>
            <Input id="a-pass" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
          </Field>
        </FieldGroup>
        <Button type="submit" className="w-full">
          登录
        </Button>
      </form>
    </LoginShell>
  );
}
