import { useState } from "react";
import { useResource } from "../../hooks/use-resource";
import { api } from "../../lib/api";
import { Blank, Refresh, ResourceState } from "../../components/page";
import { BScoreConfig } from "./bscore-config";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import type { ColumnDef } from "@tanstack/react-table";
import { CursorPagination, DataTable } from "../../components/data-table";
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

type Standing = BSnapshot["standings"][number];
type Award = BSnapshot["targets"][number]["awards"][number];

function standingColumns(contestant: boolean): ColumnDef<Standing>[] {
  const number = "text-right tabular-nums";
  return [
    {
      id: "pos",
      header: "排名",
      cell: ({ row }) => (
        <span className="tabular-nums">{row.original.pos}</span>
      ),
    },
    { id: "team", header: "队伍", cell: ({ row }) => row.original.team_name },
    ...(contestant
      ? []
      : ([
          {
            id: "base",
            header: () => <div className="text-right">已处理原分</div>,
            cell: ({ row }) => (
              <div className={number}>{row.original.base_score}</div>
            ),
          },
          {
            id: "deduction",
            header: () => <div className="text-right">扣减</div>,
            cell: ({ row }) => (
              <div className={number}>
                {row.original.base_score - row.original.score}
              </div>
            ),
          },
        ] as ColumnDef<Standing>[])),
    {
      id: "score",
      header: () => <div className="text-right">分数</div>,
      cell: ({ row }) => (
        <div className={`${number} font-semibold`}>{row.original.score}</div>
      ),
    },
  ];
}

const awardColumns: ColumnDef<Award>[] = [
  {
    id: "objective",
    header: "计分目标",
    cell: ({ row }) => row.original.objective_key,
  },
  { id: "base", header: "原奖励", cell: ({ row }) => row.original.base_score },
  {
    id: "deduction",
    header: "扣减",
    cell: ({ row }) => row.original.base_score - row.original.net_score,
  },
  { id: "net", header: "净分", cell: ({ row }) => row.original.net_score },
];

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
                    <DataTable
                      columns={standingColumns(contestant)}
                      data={data.data.standings}
                      getRowId={(t) => t.team_id}
                      pageSize={25}
                      label="B 榜排名"
                    />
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
                            <DataTable
                              columns={awardColumns}
                              data={t.awards}
                              getRowId={(a) => String(a.award_id)}
                              pagination="none"
                              capHeight={false}
                              label="环境计分目标扣减"
                            />
                          </div>
                        </details>
                      ))}
                      <CursorPagination
                        label="环境明细分页"
                        summary="环境明细"
                        page={cursors.length}
                        busy={data.refreshing}
                        hasNext={!!data.data.next}
                        onPrevious={() =>
                          setCursors((previous) => previous.slice(0, -1))
                        }
                        onNext={() => {
                          const next = data.data?.next;
                          if (next)
                            setCursors((previous) => [...previous, next]);
                        }}
                      />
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
