import { useState } from "react";
import { useResource } from "../../hooks/use-resource";
import { api } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { ResourceState } from "../../components/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import {
  Table,
  TableHeader,
  TableBody,
  TableHead,
  TableRow,
  TableCell,
} from "@/components/ui/table";
interface BSnapshot {
  enabled: boolean;
  snapshot_at: string;
  next?: string;
  config?: { publisher: string; accept_until: string };
  standings: {
    team_id: string;
    team_name: string;
    base_score: number;
    score: number;
    pos: number;
  }[];
  targets: {
    assignment_id: string;
    scenario_revision_id: string;
    generation: number;
    team_name: string;
    match_id: string;
    display_name: string;
    deduction_basis_points: number;
    applied_basis_points: number;
    accepted_version: number;
    applied_version: number;
    status: string;
    calculated_at?: string;
    basis_observed_at?: string;
    awards: {
      award_id: number;
      objective_key: string;
      base_score: number;
      net_score: number;
      applied_basis_points?: number;
      deduction_source?: "environment" | "objective";
    }[];
    objective_adjustments?: {
      objective_key: string;
      deduction_basis_points: number;
      applied_basis_points: number;
      accepted_version: number;
      applied_version: number;
      use_environment_default: boolean;
      status: string;
    }[];
  }[];
}
const states: Record<string, string> = {
  current: "已应用",
  pending: "等待更新",
  stale: "数据已过期",
  no_instruction: "尚无扣减指令",
};
export function BScoreView({
  campaignId,
  contestant,
}: {
  campaignId: string;
  contestant: boolean;
}) {
  return (
    <BScoreContent
      key={`${contestant}:${campaignId}`}
      campaignId={campaignId}
      contestant={contestant}
    />
  );
}
function BScoreContent({
  campaignId,
  contestant,
}: {
  campaignId: string;
  contestant: boolean;
}) {
  const [after, setAfter] = useState("");
  const url = contestant
    ? "/v1/contestant/b-score/snapshot"
    : `/v1/campaigns/${encodeURIComponent(campaignId)}/b-score/snapshot`;
  const data = useResource(
    `bscore:${contestant}:${campaignId}:${after}`,
    () =>
      api.get<BSnapshot>(`${url}?after=${encodeURIComponent(after)}&limit=50`),
    15000,
  );
  const [publisher, setPublisher] = useState("");
  const [until, setUntil] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  async function save() {
    setPending(true);
    setError("");
    try {
      if (!publisher.trim() || !until)
        throw new Error("请填写发布服务身份和接收截止时间");
      await api.post(
        `/v1/campaigns/${encodeURIComponent(campaignId)}/b-score/config`,
        { publisher, accept_until: new Date(until).toISOString() },
      );
      data.refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPending(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle role="heading" aria-level={2}>
          B 榜 · 扣减后成绩
        </CardTitle>
        <CardDescription>
          基于 A
          榜已获得奖励异步计算。比例由分析服务发布；相同净分并列，更新速度不影响同分名次。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Button
          variant="outline"
          disabled={data.refreshing}
          onClick={() => data.refresh()}
        >
          刷新 B 榜
        </Button>
        <ResourceState resource={data}>
          {data.data && (
            <>
              {!data.data.enabled ? (
                <p>本场尚未启用 B 榜。</p>
              ) : (
                <>
                  <p className="text-sm text-muted-foreground">
                    读取时间：{new Date(data.data.snapshot_at).toLocaleString()}
                    。各环境处理进度不同，当前 B 榜不表示全部检测已经完成。
                  </p>
                  {data.data.standings.length === 0 ? (
                    <p>暂无红队成绩。</p>
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>B 排名</TableHead>
                          <TableHead>队伍</TableHead>
                          <TableHead>已处理原分</TableHead>
                          <TableHead>扣减</TableHead>
                          <TableHead>B 净分</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {data.data.standings.map((t) => (
                          <TableRow key={t.team_id}>
                            <TableCell>{t.pos}</TableCell>
                            <TableCell>{t.team_name}</TableCell>
                            <TableCell>{t.base_score}</TableCell>
                            <TableCell>{t.base_score - t.score}</TableCell>
                            <TableCell>{t.score}</TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                  {data.data.targets.map((t) => (
                    <details
                      key={t.assignment_id}
                      className="rounded-md border p-3"
                      open
                    >
                      <summary className="cursor-pointer font-medium">
                        {t.team_name} · {t.display_name} · G{t.generation}
                      </summary>
                      <div className="mt-3 flex flex-col gap-2">
                        <p className="break-all text-xs text-muted-foreground">
                          对局 {t.match_id} · 环境 {t.assignment_id}
                        </p>
                        <p>{states[t.status] ?? t.status}</p>
                        <p>
                          已应用 {t.applied_basis_points / 100}% · 已接收{" "}
                          {t.deduction_basis_points / 100}%
                        </p>
                        {t.objective_adjustments?.length ? (
                          <p className="text-xs text-muted-foreground">
                            计分点独立扣减：
                            {t.objective_adjustments
                              .map(
                                (a) =>
                                  `${a.objective_key} · ${a.use_environment_default ? `已应用 ${a.applied_basis_points / 100}% / ${a.status === "pending" ? "待恢复环境默认" : "继承环境默认"}` : `已应用 ${a.applied_basis_points / 100}% / 已接收 ${a.deduction_basis_points / 100}%`}（${states[a.status] ?? a.status}）`,
                              )
                              .join("、")}
                          </p>
                        ) : null}
                        <p className="text-xs text-muted-foreground">
                          指令版本 {t.applied_version}/{t.accepted_version} ·
                          计算于{" "}
                          {t.calculated_at
                            ? new Date(t.calculated_at).toLocaleString()
                            : "尚未计算"}
                        </p>
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>计分目标</TableHead>
                              <TableHead>原奖励</TableHead>
                              <TableHead>扣减</TableHead>
                              <TableHead>净分</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {t.awards.map((a) => (
                              <TableRow key={a.award_id}>
                                <TableCell>{a.objective_key}</TableCell>
                                <TableCell>{a.base_score}</TableCell>
                                <TableCell>
                                  {a.base_score - a.net_score}
                                </TableCell>
                                <TableCell>{a.net_score}</TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      </div>
                    </details>
                  ))}
                  <div className="flex gap-2">
                    <Button
                      variant="outline"
                      disabled={!after}
                      onClick={() => setAfter("")}
                    >
                      环境第一页
                    </Button>
                    <Button
                      variant="outline"
                      disabled={!data.data.next}
                      onClick={() => setAfter(data.data?.next ?? "")}
                    >
                      更多环境
                    </Button>
                  </div>
                </>
              )}
              {!contestant && (
                <details className="rounded-md border p-3">
                  <summary className="cursor-pointer">B 榜服务配置</summary>
                  <div className="mt-3 flex flex-col gap-3">
                    <p>
                      配置绑定的服务身份和接收截止时间，不修改 A
                      榜策略或直接编辑成绩。归档后仍可在截止前补交分析结果。
                    </p>
                    {data.data.config && (
                      <p>
                        当前发布方：{data.data.config.publisher} · 截止：
                        {new Date(
                          data.data.config.accept_until,
                        ).toLocaleString()}
                      </p>
                    )}
                    <Input
                      aria-label="扣减发布服务身份"
                      placeholder="与服务凭据的身份一致"
                      value={publisher}
                      onChange={(e) => setPublisher(e.target.value)}
                      maxLength={80}
                    />
                    <Input
                      aria-label="扣减接收截止时间"
                      type="datetime-local"
                      value={until}
                      onChange={(e) => setUntil(e.target.value)}
                    />
                    {error && (
                      <p role="alert" className="text-destructive">
                        {error}
                      </p>
                    )}
                    <Button disabled={pending} onClick={save}>
                      保存 B 榜配置
                    </Button>
                  </div>
                </details>
              )}
            </>
          )}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
