import { useState } from "react";
import { Button, SegmentedControl, TextField } from "@radix-ui/themes";
import { ArrowRight, ShieldCheck } from "@phosphor-icons/react";
import type { ConsoleRole, ConsoleSession } from "../api/types";
import { normalizeAssignmentID } from "../api/session";

export function Login({ onConnect }: { onConnect: (session: ConsoleSession) => void }) {
  const [baseURL, setBaseURL] = useState(window.location.origin);
  const [role, setRole] = useState<ConsoleRole>("team");
  const [token, setToken] = useState("");
  const [assignmentID, setAssignmentID] = useState("");
  return <main className="login-shell">
    <section className="login-intro">
      <div className="brand"><ShieldCheck size={24} weight="duotone" /> CyberField</div>
      <h1>进入你的赛题空间</h1>
      <p>控制台负责安全操作，拓扑房间负责探索。所有动作仍由 CyberField API 鉴权和审计。</p>
    </section>
    <form className="login-form" onSubmit={(event) => { event.preventDefault(); onConnect({ baseURL: baseURL.trim(), role, token: token.trim(), assignmentID: normalizeAssignmentID(assignmentID) }); }}>
      <h2>连接控制平面</h2>
      <label>身份</label>
      <SegmentedControl.Root value={role} onValueChange={(value) => setRole(value as ConsoleRole)}>
        <SegmentedControl.Item value="team">参赛团队</SegmentedControl.Item>
        <SegmentedControl.Item value="admin">管理员</SegmentedControl.Item>
      </SegmentedControl.Root>
      <label htmlFor="api">API 地址</label>
      <TextField.Root id="api" value={baseURL} onChange={(event) => setBaseURL(event.target.value)} required />
      {role === "team" && <>
        <label htmlFor="assignment">Assignment ID</label>
        <TextField.Root id="assignment" value={assignmentID} onChange={(event) => setAssignmentID(event.target.value)} required />
      </>}
      <label htmlFor="token">访问令牌</label>
      <TextField.Root id="token" type="password" value={token} onChange={(event) => setToken(event.target.value)} required />
      <Button type="submit" size="3">{role === "team" ? "打开房间" : "进入管理台"} <ArrowRight /></Button>
    </form>
  </main>;
}
