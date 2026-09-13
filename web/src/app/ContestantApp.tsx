import { useState, type FormEvent } from "react";
import { ToastProvider, useToast } from "../components/toast";
import { Brand } from "../components/brand";
import { LoginShell } from "../components/login-shell";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import ContestantView from "../views/contestant";

const TOKEN_KEY = "cyberfield_contestant_token";

export default function ContestantApp() {
  return (
    <ToastProvider>
      <ContestantShell />
    </ToastProvider>
  );
}

function ContestantShell() {
  const toast = useToast();
  const [token, setToken] = useState<string | null>(() => localStorage.getItem(TOKEN_KEY));
  const [tokenInput, setTokenInput] = useState("");

  function login(e: FormEvent) {
    e.preventDefault();
    const t = tokenInput.trim();
    const parts = t.split(".");
    if (parts.length !== 4 || parts[0] !== "cyberfield") {
      toast("无效 token", "error");
      return;
    }
    localStorage.setItem(TOKEN_KEY, t);
    setToken(t);
    toast("登录成功");
  }

  function logout() {
    localStorage.removeItem(TOKEN_KEY);
    setToken(null);
  }

  if (!token) {
    return (
      <LoginShell subtitle="选手门户" title="选手登录" description="粘贴管理员发放的 token 登录">
        <form onSubmit={login} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="c-token">登录 token</Label>
            <Input
              id="c-token"
              type="password"
              value={tokenInput}
              onChange={(e) => setTokenInput(e.target.value)}
              placeholder="粘贴管理员发放的 token"
              required
            />
          </div>
          <Button type="submit" className="w-full">
            登录
          </Button>
          <p className="text-xs text-muted-foreground">token 形如 cyberfield.campaign.team.sig。</p>
        </form>
      </LoginShell>
    );
  }

  return (
    <div className="min-h-screen">
      <header className="border-b bg-card">
        <div className="mx-auto flex max-w-4xl items-center gap-3 px-6 py-3">
          <Brand subtitle="选手门户" />
          <div className="flex-1" />
          <Button size="sm" variant="outline" onClick={logout}>
            退出登录
          </Button>
        </div>
      </header>
      <main className="mx-auto max-w-4xl px-6 py-6">
        <ContestantView token={token} onLogout={logout} />
      </main>
    </div>
  );
}
