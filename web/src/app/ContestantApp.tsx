import { useState, type FormEvent } from "react";
import { Toaster } from "../components/ui/toast";
import { TooltipProvider } from "../components/ui/tooltip";
import { notify } from "../lib/notify";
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
  SidebarHeader,
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "../components/ui/sidebar";
import ContestantView from "../views/contestant";

const TOKEN_KEY = "cyberfield_contestant_token";

export default function ContestantApp() {
  return (
    <Toaster>
      <TooltipProvider>
        <ContestantShell />
      </TooltipProvider>
    </Toaster>
  );
}

function ContestantShell() {
  const [token, setToken] = useState<string | null>(() => localStorage.getItem(TOKEN_KEY));
  const [tokenInput, setTokenInput] = useState("");

  function login(e: FormEvent) {
    e.preventDefault();
    const t = tokenInput.trim();
    const parts = t.split(".");
    if (parts.length !== 4 || parts[0] !== "cyberfield") {
      notify("无效 token", "error");
      return;
    }
    localStorage.setItem(TOKEN_KEY, t);
    setToken(t);
    notify("登录成功");
  }

  function logout() {
    localStorage.removeItem(TOKEN_KEY);
    setToken(null);
  }

  if (!token) {
    return (
      <LoginShell subtitle="选手门户" title="选手登录" description="粘贴管理员发放的 token 登录">
        <form onSubmit={login} className="flex flex-col gap-4">
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="c-token">登录 token</FieldLabel>
              <Input
                id="c-token"
                type="password"
                value={tokenInput}
                onChange={(e) => setTokenInput(e.target.value)}
                placeholder="粘贴管理员发放的 token"
                required
              />
            </Field>
          </FieldGroup>
          <Button type="submit" className="w-full">
            登录
          </Button>
          <p className="text-xs text-muted-foreground">token 形如 cyberfield.campaign.team.sig。</p>
        </form>
      </LoginShell>
    );
  }

  return (
    <SidebarProvider>
      <Sidebar>
        <SidebarHeader className="px-4 py-4">
          <Brand subtitle="选手门户" />
        </SidebarHeader>
        <SidebarContent />
        <SidebarFooter>
          <Button variant="outline" size="sm" className="w-full" onClick={logout}>
            退出登录
          </Button>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset>
        <header className="flex h-12 shrink-0 items-center gap-3 border-b px-4">
          <SidebarTrigger />
          <span className="text-sm font-medium">选手门户</span>
          <div className="flex-1" />
          <ThemeToggle />
        </header>
        <main className="mx-auto w-full max-w-5xl flex-1 px-6 py-6">
          <ContestantView token={token} onLogout={logout} />
        </main>
      </SidebarInset>
    </SidebarProvider>
  );
}
