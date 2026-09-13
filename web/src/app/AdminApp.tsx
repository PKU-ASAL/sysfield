import { useState, type FormEvent } from "react";
import { api } from "../lib/api";
import type { AdminLoginResult } from "../types";
import { clearAdminToken, getAdminToken, setAdminToken } from "../lib/auth";
import { cn } from "../lib/utils";
import { useToast, ToastProvider } from "../components/toast";
import { Brand } from "../components/brand";
import { LoginShell } from "../components/login-shell";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import CampaignsView from "../views/campaigns";
import BuildView from "../views/build";
import DetailView from "../views/detail";
import ScoreboardView from "../views/scoreboard";
import SlaView from "../views/sla";

type View = "campaigns" | "build" | "scoreboard" | "sla" | "detail";

const NAV: { id: View; label: string }[] = [
  { id: "campaigns", label: "比赛" },
  { id: "build", label: "建赛" },
  { id: "scoreboard", label: "计分" },
  { id: "sla", label: "SLA" },
];

export default function AdminApp() {
  return (
    <ToastProvider>
      <AdminInner />
    </ToastProvider>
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

  return (
    <div className="flex min-h-screen">
      <aside className="relative w-56 shrink-0 border-r bg-card">
        <div className="px-4 py-4">
          <Brand subtitle="管理控制台" />
        </div>
        <nav className="flex flex-col gap-1 px-2">
          {NAV.map((n) => (
            <button
              key={n.id}
              onClick={() => nav(n.id)}
              className={cn(
                "rounded-md px-3 py-2 text-left text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground",
                view === n.id && "bg-accent text-accent-foreground",
              )}
            >
              {n.label}
            </button>
          ))}
        </nav>
        <div className="absolute bottom-0 w-full border-t p-3">
          <Button
            size="sm"
            variant="outline"
            className="w-full"
            onClick={() => {
              clearAdminToken();
              setAuthed(false);
            }}
          >
            退出登录
          </Button>
        </div>
      </aside>
      <main className="flex-1 p-6">
        {view === "campaigns" && <CampaignsView onOpenDetail={openDetail} />}
        {view === "build" && <BuildView onDone={() => nav("campaigns")} />}
        {view === "scoreboard" && <ScoreboardView />}
        {view === "sla" && <SlaView />}
        {view === "detail" && detailId && <DetailView id={detailId} onBack={() => nav("campaigns")} />}
      </main>
    </div>
  );
}

function AdminLogin({ onSuccess }: { onSuccess: () => void }) {
  const toast = useToast();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const res = await api.post<AdminLoginResult>("/v1/auth/admin/login", { username, password });
      setAdminToken(res.token);
      toast("登录成功");
      onSuccess();
    } catch (err) {
      toast(`登录失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  return (
    <LoginShell subtitle="管理控制台" title="管理员登录" description="输入管理员账号密码进入控制台">
      <form onSubmit={submit} className="space-y-4">
        <div className="space-y-1.5">
          <Label htmlFor="a-user">用户名</Label>
          <Input id="a-user" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="a-pass">密码</Label>
          <Input id="a-pass" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
        </div>
        <Button type="submit" className="w-full">
          登录
        </Button>
      </form>
    </LoginShell>
  );
}
