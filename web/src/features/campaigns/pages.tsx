import { useState } from "react";
import { Link } from "react-router-dom";
import { Plus, ArrowRight, MoreHorizontal, Trophy } from "lucide-react";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type { CampaignList, AssignmentList, ScenarioDetail, CampaignScenario } from "../../types";
import { CAMPAIGN_STATE, fmtTime } from "../../lib/format";
import {
  Page,
  LinkButton,
  ResourceState,
  Refresh,
  Blank,
  Choice,
  Pagination,
  useFilters,
  Confirm,
} from "../../components/page";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DataTable } from "../../components/data-table";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "../../components/ui/chart";
import { BarChart, Bar, XAxis, YAxis, CartesianGrid } from "recharts";
import type { ColumnDef } from "@tanstack/react-table";
import { Input } from "../../components/ui/input";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "../../components/ui/table";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
  CardDescription,
} from "../../components/ui/card";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "../../components/ui/sheet";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "../../components/ui/dropdown-menu";
import { campaignUrl, useCampaign } from "./context";
import { notify } from "../../lib/notify";

export function CampaignListPage() {
  const resource = useResource(
    "campaigns",
    () => adminApi.get<CampaignList>("/v1/campaigns"),
    15000,
  );
  async function campaignAction(id: string, action: "open" | "archive") {
    try {
      await adminApi.post(`/v1/campaigns/${encodeURIComponent(id)}/${action}`);
      resource.refresh();
      notify(action === "open" ? "开赛已受理" : "归档已受理");
    } catch (error) {
      notify(error instanceof Error ? error.message : String(error), "error");
    }
  }
  const { params, set } = useFilters();
  const q = params.get("q") ?? "";
  const state = params.get("state") ?? "";
  const filtered = (resource.data?.campaigns ?? []).filter(
    (c) =>
      (!state || c.state === state) &&
      `${c.name} ${c.id}`.toLowerCase().includes(q.toLowerCase()),
  );
  const page = Math.min(
    Math.max(1, Number(params.get("page")) || 1),
    Math.max(1, Math.ceil(filtered.length / 15)),
  );
  return (
    <Page
      title="比赛"
      description="从这里进入一场比赛，完成筹备、观察运行状态或回顾成绩。"
      actions={
        <LinkButton to="/admin/campaigns/new">
          <Plus data-icon="inline-start" />
          新建比赛
        </LinkButton>
      }
    >
      <div className="flex flex-wrap items-center gap-3">
        <Input
          aria-label="搜索比赛"
          placeholder="搜索比赛名称或标识"
          value={q}
          onChange={(e) => set("q", e.target.value)}
          className="max-w-sm"
        />
        <Choice
          label="比赛状态"
          value={state}
          onChange={(v) => set("state", v)}
          options={[
            { value: "", label: "全部状态" },
            ...Object.entries(CAMPAIGN_STATE).map(([value, s]) => ({
              value,
              label: s.label,
            })),
          ]}
        />
        <div className="ml-auto">
          <Refresh resource={resource} />
        </div>
      </div>
      <ResourceState resource={resource}>
        {filtered.length ? (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>比赛</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>比赛时间</TableHead>
                  <TableHead className="text-right">更多</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.slice((page - 1) * 15, page * 15).map((c) => (
                  <TableRow key={c.id}>
                    <TableCell>
                      <Link
                        className="font-medium hover:text-primary hover:underline"
                        to={campaignUrl(c.id)}
                      >
                        {c.name}
                      </Link>
                      <div className="mt-1 font-mono text-xs text-muted-foreground">
                        {c.id}
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={
                          (
                            CAMPAIGN_STATE[c.state] ?? {
                              variant: "info" as const,
                            }
                          ).variant
                        }
                      >
                        {
                          (
                            CAMPAIGN_STATE[c.state] ?? {
                              label: c.state || "未知状态",
                            }
                          ).label
                        }
                      </Badge>
                    </TableCell>
                    <TableCell className="text-sm text-muted-foreground">
                      <div>{fmtTime(c.window_open_at)}</div>
                      <div className="mt-1">
                        至 {fmtTime(c.window_close_at)}
                      </div>
                    </TableCell>
                    <TableCell className="text-right">
                      <DropdownMenu>
                        <DropdownMenuTrigger>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`${c.name}的更多操作`}
                          >
                          <MoreHorizontal />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuGroup>
                            {c.state === "committed" && (
                              <DropdownMenuItem
                                onClick={(event) => { event.preventDefault(); event.stopPropagation(); void campaignAction(c.id, "open"); }}
                              >
                                开赛
                              </DropdownMenuItem>
                            )}
                            {(c.state === "open" || c.state === "closed") && (
                              <DropdownMenuItem
                                onClick={(event) => { event.preventDefault(); event.stopPropagation(); void campaignAction(c.id, "archive"); }}
                              >
                                归档
                              </DropdownMenuItem>
                            )}
                            {!["committed", "open", "closed"].includes(c.state) && (
                              <DropdownMenuItem disabled>当前状态无可用操作</DropdownMenuItem>
                            )}
                          </DropdownMenuGroup>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <Pagination
              count={filtered.length}
              page={page}
              onChange={(v) => set("page", String(v))}
            />
          </>
        ) : (
          <Blank
            title={q || state ? "没有匹配的比赛" : "还没有比赛"}
            description="创建一场比赛，选择赛题后邀请参赛队伍。"
          />
        )}
      </ResourceState>
    </Page>
  );
}
export function OverviewPage() {
  const { campaign: c, refresh } = useCampaign();
  const resource = useResource(
    `assignments:${c.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(c.id)}/assignments`,
      ),
    15000,
  );
  async function act(action: string) {
    await adminApi.post(`/v1/campaigns/${encodeURIComponent(c.id)}/${action}`);
    notify(action === "open" ? "开赛已受理，环境正在准备" : "归档已受理");
    refresh();
    resource.refresh();
  }
  return (
    <Page
      title="比赛概览"
      description={`${c.name} · ${c.id}`}
      actions={
        <>
          <Badge
            variant={
              (CAMPAIGN_STATE[c.state] ?? { variant: "info" as const }).variant
            }
          >
            {
              (CAMPAIGN_STATE[c.state] ?? { label: c.state || "未知状态" })
                .label
            }
          </Badge>
          {c.state === "committed" && (
            <Confirm
              label="开赛"
              title={`开始 ${c.name}？`}
              description="开赛后将开始准备环境，就绪状态会持续更新。"
              action={() => act("open")}
            />
          )}{" "}
          {["open", "committed"].includes(c.state) && (
            <Confirm
              label="归档比赛"
              title={`归档 ${c.name}？`}
              description="比赛将归档，环境按比赛生命周期回收。成绩与历史信息仍可查看。"
              destructive
              action={() => act("archive")}
            />
          )}
        </>
      }
    >
      <div className="grid gap-4 lg:grid-cols-[1.2fr_1fr]">
        <Card><CardHeader className="pb-2"><CardTitle>环境概况</CardTitle><CardDescription>当前比赛环境收敛状态</CardDescription></CardHeader><CardContent><ChartContainer config={{ environments: { label: "环境", color: "var(--chart-1)" } } satisfies ChartConfig} className="h-36 w-full"><BarChart data={[{name:"就绪",value:resource.data?.ready_count ?? 0},{name:"失败",value:resource.data?.failed_count ?? 0},{name:"处理中",value:Math.max(0,(resource.data?.assignments.length ?? 0)-(resource.data?.ready_count ?? 0)-(resource.data?.failed_count ?? 0))}]}><CartesianGrid vertical={false} /><XAxis dataKey="name" tickLine={false} axisLine={false} /><YAxis allowDecimals={false} width={28} /><ChartTooltip content={<ChartTooltipContent />} /><Bar dataKey="value" fill="var(--color-environments)" radius={4} /></BarChart></ChartContainer></CardContent></Card>
        <Card><CardHeader className="pb-2"><CardTitle>比赛配置</CardTitle><CardDescription>赛题和参赛规模</CardDescription></CardHeader><CardContent className="grid grid-cols-2 gap-3 text-sm"><div><div className="text-muted-foreground">赛题</div><strong>{c.scenarios.length}</strong></div><div><div className="text-muted-foreground">队伍</div><strong>{c.teams.length}</strong></div></CardContent></Card>
      </div>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-7">
        {[["开赛时间", fmtTime(c.window_open_at)], ["结束时间", fmtTime(c.window_close_at)], ["题面提示", ({low:"基础提示",mid:"适量提示",high:"详细提示"} as Record<string,string>)[c.disclosure] ?? c.disclosure], ["就绪环境", resource.data?.ready_count ?? "未知"], ["失败环境", resource.data?.failed_count ?? "未知"], ["环境总数", resource.data?.assignments.length ?? "未知"], ["参赛队伍", c.teams.length]].map(([label, value]) => <Card key={label}><CardHeader className="pb-2"><CardDescription>{label}</CardDescription></CardHeader><CardContent><strong className="text-sm tabular-nums">{value}</strong></CardContent></Card>)}
      </div>
    </Page>
  );
}
export function ChallengePage() {
  const { campaign } = useCampaign();
  const [revision, setRevision] = useState<string>();
  return (
    <Page
      title="比赛赛题"
      description="查看本场比赛的赛题配置。已发布的赛题以固定版本参与比赛。"
    >
      <DataTable data={campaign.scenarios} columns={[{accessorKey:"display_name",header:"赛题"},{accessorKey:"revision_id",header:"版本",cell:({row})=><span className="font-mono text-xs text-muted-foreground">{row.original.revision_id}</span>},{id:"actions",header:"操作",cell:({row})=><Button variant="outline" size="sm" onClick={()=>setRevision(row.original.revision_id)}>预览题面</Button>}] as ColumnDef<CampaignScenario, unknown>[]} />
      {!campaign.scenarios.length && <Blank title="暂无赛题" />}
      <Sheet
        open={!!revision}
        onOpenChange={(v) => !v && setRevision(undefined)}
      >
        <SheetContent className="overflow-y-auto sm:max-w-xl">
          <SheetHeader>
            <SheetTitle>题面预览</SheetTitle>
            <SheetDescription>管理员可检查各披露档位的内容。</SheetDescription>
          </SheetHeader>
          {revision && <ScenarioPreview revision={revision} />}
        </SheetContent>
      </Sheet>
    </Page>
  );
}
export function ScenarioPreview({ revision }: { revision: string }) {
  const r = useResource(`scenario:${revision}`, () =>
    adminApi.get<ScenarioDetail>(
      `/v1/scenarios/${encodeURIComponent(revision)}`,
    ),
  );
  return (
    <div className="p-5">
      <ResourceState resource={r}>
        {r.data && (
          <div className="flex flex-col gap-6">
            <h2 className="text-lg font-semibold">{r.data.name}</h2>
            <p className="whitespace-pre-wrap text-sm leading-7">
              {r.data.description}
            </p>
            {[
              ["基础提示", r.data.task_low],
              ["适量提示", r.data.task_mid],
              ["详细提示", r.data.task_high],
            ]
              .filter(([, text]) => text)
              .map(([label, text]) => (
                <section key={label}>
                  <h3 className="mb-3 font-medium">{label}</h3>
                  <div className="task-prose">{text}</div>
                </section>
              ))}
          </div>
        )}
      </ResourceState>
    </div>
  );
}
