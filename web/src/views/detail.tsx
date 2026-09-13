import { useEffect, useState, type FormEvent } from "react";
import { adminApi as api } from "../lib/api";
import type { AddTeamResult, AssignmentList, AssignmentSummary, CampaignDetail, TokenResult } from "../types";
import { CAMPAIGN_STATE, PHASE } from "../lib/format";
import { notify } from "../lib/notify";
import { Button } from "../components/ui/button";
import { Badge, type BadgeVariant } from "../components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Empty, EmptyHeader, EmptyTitle } from "../components/ui/empty";
import { Input } from "../components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";

const OUTCOME: Record<string, { label: string; variant: BadgeVariant }> = {
  ready: { label: "就绪", variant: "ok" },
  failed: { label: "失败", variant: "bad" },
  destroyed: { label: "已销毁", variant: "info" },
};

export default function DetailView({ id, onBack }: { id: string; onBack: () => void }) {
  const [detail, setDetail] = useState<CampaignDetail | null>(null);
  const [assignments, setAssignments] = useState<AssignmentList | null>(null);

  async function loadDetail() {
    try {
      setDetail(await api.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`));
    } catch (e) {
      notify(e instanceof Error ? e.message : String(e), "error");
    }
  }

  async function loadAssignments() {
    try {
      setAssignments(await api.get<AssignmentList>(`/v1/campaigns/${encodeURIComponent(id)}/assignments`));
    } catch {
      // 轮询失败静默，下一轮重试
    }
  }

  useEffect(() => {
    loadDetail();
    loadAssignments();
    const t = setInterval(loadAssignments, 15000);
    return () => clearInterval(t);
  }, [id]);

  async function act(action: "open" | "archive") {
    try {
      await api.post(`/v1/campaigns/${encodeURIComponent(id)}/${action}`);
      notify(action === "open" ? `已开赛 ${id}` : `已归档 ${id}`);
      loadDetail();
      if (action === "archive") onBack();
    } catch (e) {
      notify(`${action} 失败: ${e instanceof Error ? e.message : String(e)}`, "error");
    }
  }

  async function reset(assignmentId: string) {
    try {
      await api.post(`/v1/assignments/${encodeURIComponent(assignmentId)}/reset`);
      notify(`已受理重置 ${assignmentId}`);
      loadAssignments();
    } catch (e) {
      notify(`重置失败: ${e instanceof Error ? e.message : String(e)}`, "error");
    }
  }

  const [newTeamName, setNewTeamName] = useState("");

  async function addTeam(e: FormEvent) {
    e.preventDefault();
    try {
      const res = await api.post<AddTeamResult>(`/v1/campaigns/${encodeURIComponent(id)}/teams`, { name: newTeamName.trim() || undefined });
      setNewTeamName("");
      notify(`已加队 ${res.team_id}，token 已复制`);
      navigator.clipboard?.writeText(res.token);
      loadDetail();
    } catch (err) {
      notify(`加队失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  async function copyToken(teamId: string) {
    try {
      const res = await api.post<TokenResult>("/v1/admin/tokens", { campaign_id: id, team_id: teamId });
      navigator.clipboard?.writeText(res.token);
      notify(`已复制 ${teamId} 的 token`);
    } catch (err) {
      notify(`复制失败: ${err instanceof Error ? err.message : String(err)}`, "error");
    }
  }

  if (!detail) return null;
  const st = CAMPAIGN_STATE[detail.state];

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-3">
        <Button size="sm" variant="outline" onClick={onBack}>
          &larr; 返回
        </Button>
        <h2 className="text-lg font-semibold">{detail.name}</h2>
        <Badge variant={st.variant}>{st.label}</Badge>
        <div className="flex-1" />
        <Button size="sm" variant="outline" disabled={detail.state !== "committed"} onClick={() => act("open")}>
          开赛
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={!(detail.state === "open" || detail.state === "committed")}
          onClick={() => act("archive")}
        >
          归档
        </Button>
      </div>

      <div className="grid grid-cols-3 gap-4">
        <Stat label="就绪" value={assignments?.ready_count} tone="ok" />
        <Stat label="失败" value={assignments?.failed_count} tone="bad" />
        <Stat label="环境总数" value={assignments?.assignments.length} />
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">队伍</CardTitle>
          </CardHeader>
          <CardContent>
            <form onSubmit={addTeam} className="mb-3 flex gap-2">
              <Input value={newTeamName} onChange={(e) => setNewTeamName(e.target.value)} placeholder="队伍名（可选）" className="h-8" />
              <Button type="submit" size="sm">
                新建队伍
              </Button>
            </form>
            <ul className="divide-y">
              {detail.teams.map((t) => (
                <li key={t.id} className="flex items-center justify-between py-2 text-sm">
                  <div className="min-w-0">
                    <span className="font-medium">{t.name || t.id}</span>
                    <span className="ml-2 font-mono text-xs text-muted-foreground">{t.id}</span>
                  </div>
                  <Button size="sm" variant="outline" onClick={() => copyToken(t.id)}>
                    复制 token
                  </Button>
                </li>
              ))}
              {detail.teams.length === 0 && <li className="py-2 text-sm text-muted-foreground">暂无队伍</li>}
            </ul>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="text-base">赛题</CardTitle>
          </CardHeader>
          <CardContent>
            <ul className="divide-y">
              {detail.scenarios.map((s) => (
                <li key={s.revision_id} className="flex justify-between py-2 text-sm">
                  <span className="font-medium">{s.display_name}</span>
                  <span className="font-mono text-xs text-muted-foreground">{s.revision_id}</span>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">环境状态</CardTitle>
        </CardHeader>
        <CardContent>
          {(assignments?.assignments ?? []).length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>暂无环境</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>assignment_id</TableHead>
                  <TableHead>队伍</TableHead>
                  <TableHead>赛题</TableHead>
                  <TableHead>阶段</TableHead>
                  <TableHead>结果</TableHead>
                  <TableHead>失败信息</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {(assignments?.assignments ?? []).map((a) => (
                  <AssignmentRow key={a.assignment_id} a={a} onReset={() => reset(a.assignment_id)} />
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

function Stat({ label, value, tone }: { label: string; value: number | undefined; tone?: BadgeVariant }) {
  return (
    <Card>
      <CardContent className="p-4">
        <div className="text-2xl font-bold tabular-nums" style={tone ? { color: `var(--${tone})` } : undefined}>
          {value ?? "—"}
        </div>
        <div className="mt-1 text-xs text-muted-foreground">{label}</div>
      </CardContent>
    </Card>
  );
}

function AssignmentRow({ a, onReset }: { a: AssignmentSummary; onReset: () => void }) {
  const phase = PHASE[a.phase];
  const outcome = a.outcome ? OUTCOME[a.outcome] : null;
  return (
    <TableRow>
      <TableCell className="font-mono text-xs text-muted-foreground">{a.assignment_id}</TableCell>
      <TableCell>{a.team_id}</TableCell>
      <TableCell className="font-mono text-xs text-muted-foreground">{a.scenario_revision_id}</TableCell>
      <TableCell>
        <Badge variant={phase.variant}>{phase.label}</Badge>
      </TableCell>
      <TableCell>{outcome ? <Badge variant={outcome.variant}>{outcome.label}</Badge> : "—"}</TableCell>
      <TableCell className="max-w-60 text-xs text-muted-foreground">{a.failure_message || ""}</TableCell>
      <TableCell className="whitespace-nowrap text-right">
        <Button size="sm" variant="outline" onClick={onReset}>
          重置
        </Button>
      </TableCell>
    </TableRow>
  );
}
