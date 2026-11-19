import { useState } from "react";
import { useResource } from "../../hooks/use-resource";
import { api } from "../../lib/api";
import { Blank, Refresh, ResourceState } from "../../components/page";
import { Button } from "@/components/ui/button";
import { BScoreConfig } from "./bscore-config";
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
  const [cursors, setCursors] = useState<string[]>([""]);
  const after = cursors[cursors.length - 1];
  const url = contestant
    ? "/v1/contestant/b-score/snapshot"
    : "/v1/b-score/snapshot";
  const data = useResource(
    `bscore:${contestant}:${campaignId}:${after}`,
    () =>
      api.get<BSnapshot>(
        `${url}?${contestant ? "" : `campaign_id=${encodeURIComponent(campaignId)}&`}after=${encodeURIComponent(after)}&limit=50`,
      ),
    15000,
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle role="heading" aria-level={2}>
          {contestant ? "B 榜" : "B 榜 · 扣减后成绩"}
        </CardTitle>
        {!contestant && (
          <CardDescription>
            异步计算扣减后成绩，同分并列。排名与环境明细来自当前 B 榜快照。
          </CardDescription>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <Refresh resource={data} />
          {!contestant && data.data && (
            <BScoreConfig
              campaignId={campaignId}
              config={data.data.config}
              onSaved={data.refresh}
            />
          )}
        </div>
        {data.error && data.data && (
          <p role="status" className="text-sm text-muted-foreground">
            更新失败，当前显示上次成功数据。
          </p>
        )}
        <ResourceState resource={data}>
          {data.data && (
            <>
              {!data.data.enabled ? (
                <Blank title="本场尚未启用 B 榜" />
              ) : (
                <>
                  {!contestant && (
                    <p className="text-sm text-muted-foreground">
                      快照时间：
                      {new Date(data.data.snapshot_at).toLocaleString()}
                      。各环境处理进度不同，当前 B 榜不表示全部检测已经完成。
                    </p>
                  )}
                  {data.data.standings.length === 0 ? (
                    <Blank title="暂无成绩" />
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>排名</TableHead>
                          <TableHead>队伍</TableHead>
                          {!contestant && (
                            <>
                              <TableHead className="text-right">
                                已处理原分
                              </TableHead>
                              <TableHead className="text-right">扣减</TableHead>
                            </>
                          )}
                          <TableHead className="text-right">分数</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {data.data.standings.map((t) => (
                          <TableRow key={t.team_id}>
                            <TableCell className="tabular-nums">
                              {t.pos}
                            </TableCell>
                            <TableCell>{t.team_name}</TableCell>
                            {!contestant && (
                              <>
                                <TableCell className="text-right tabular-nums">
                                  {t.base_score}
                                </TableCell>
                                <TableCell className="text-right tabular-nums">
                                  {t.base_score - t.score}
                                </TableCell>
                              </>
                            )}
                            <TableCell className="text-right font-semibold tabular-nums">
                              {t.score}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                  {!contestant && (
                    <>
                      <h3 className="text-sm font-semibold">环境扣减明细</h3>
                      {data.data.targets.length === 0 && (
                        <p className="text-sm text-muted-foreground">
                          暂无环境明细。
                        </p>
                      )}
                      {data.data.targets.map((t) => (
                        <details
                          key={t.assignment_id}
                          className="rounded-md border p-3"
                        >
                          <summary className="cursor-pointer font-medium">
                            {t.team_name} / {t.display_name} / G{t.generation}
                            <span className="ml-3 text-sm text-muted-foreground">
                              {states[t.status] ?? t.status}
                            </span>
                          </summary>
                          <div className="mt-3 flex flex-col gap-2">
                            <p className="break-all text-xs text-muted-foreground">
                              对局 {t.match_id} · 环境 {t.assignment_id}
                            </p>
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
                              指令版本 {t.applied_version}/{t.accepted_version}{" "}
                              · 计算于{" "}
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
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="mr-auto text-sm text-muted-foreground">
                          环境明细，第 {cursors.length} 页
                        </span>
                        <Button
                          variant="outline"
                          disabled={cursors.length === 1 || data.refreshing}
                          onClick={() =>
                            setCursors((previous) => previous.slice(0, -1))
                          }
                        >
                          上一页
                        </Button>
                        <Button
                          variant="outline"
                          disabled={!data.data.next || data.refreshing}
                          onClick={() => {
                            const next = data.data?.next;
                            if (next)
                              setCursors((previous) => [...previous, next]);
                          }}
                        >
                          下一页
                        </Button>
                      </div>
                    </>
                  )}
                </>
              )}
            </>
          )}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
