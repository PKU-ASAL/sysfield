import { useState } from "react";
import { ArrowRight, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import type { ConsoleRole, ConsoleSession } from "../api/types";
import { normalizeAssignmentID } from "../api/session";

export function Login({ onConnect, error }: { onConnect: (session: ConsoleSession) => Promise<void> | void; error?: string }) {
  const [baseURL, setBaseURL] = useState(window.location.origin);
  const [role, setRole] = useState<ConsoleRole>("team");
  const [token, setToken] = useState("");
  const [assignmentID, setAssignmentID] = useState("");
  const [busy, setBusy] = useState(false);

  return (
    <main className="min-h-dvh grid grid-cols-1 lg:grid-cols-[1.2fr_0.8fr]">
      <section className="flex flex-col justify-end p-8 lg:p-16 border-b lg:border-b-0 lg:border-r border-border bg-muted/30">
        <div className="flex items-center gap-2.5 text-primary mb-auto">
          <ShieldCheck className="size-6" />
          <span className="font-bold">CyberField</span>
        </div>
        <h1 className="text-4xl lg:text-6xl font-bold leading-[0.98] tracking-tight mb-5">进入你的赛题空间</h1>
        <p className="text-muted-foreground text-base leading-relaxed max-w-xl">
          控制台负责安全操作，拓扑房间负责探索。所有动作仍由 CyberField API 鉴权和审计。
        </p>
      </section>

      <form
        className="flex flex-col justify-center gap-2.5 p-8 lg:p-16"
        onSubmit={(event) => {
          event.preventDefault();
          setBusy(true);
          void Promise.resolve(onConnect({ baseURL: baseURL.trim(), role, token: token.trim(), assignmentID: normalizeAssignmentID(assignmentID) })).finally(() => setBusy(false));
        }}
      >
        <h2 className="text-xl font-semibold mb-5">连接控制平面</h2>

        <Label className="mt-2">身份</Label>
        <RadioGroup value={role} onValueChange={(value) => setRole(value as ConsoleRole)} className="flex gap-6">
          <div className="flex items-center gap-2">
            <RadioGroupItem value="team" id="role-team" />
            <Label htmlFor="role-team">参赛团队</Label>
          </div>
          <div className="flex items-center gap-2">
            <RadioGroupItem value="admin" id="role-admin" />
            <Label htmlFor="role-admin">管理员</Label>
          </div>
        </RadioGroup>

        <Label htmlFor="api" className="mt-2">API 地址</Label>
        <Input id="api" value={baseURL} onChange={(event) => setBaseURL(event.target.value)} required autoComplete="url" />

        {role === "team" && (
          <>
            <Label htmlFor="assignment" className="mt-2">Assignment ID</Label>
            <Input id="assignment" value={assignmentID} onChange={(event) => setAssignmentID(event.target.value)} required autoComplete="off" />
          </>
        )}

        <Label htmlFor="token" className="mt-2">访问令牌</Label>
        <Input id="token" type="password" value={token} onChange={(event) => setToken(event.target.value)} required autoComplete="current-password" />

        {error && <p className="text-destructive text-sm mt-3" role="alert">{error}</p>}

        <Button type="submit" size="lg" className="mt-5" disabled={busy}>
          {busy ? "连接中…" : role === "team" ? "打开房间" : "进入管理台"} <ArrowRight />
        </Button>
      </form>
    </main>
  );
}
