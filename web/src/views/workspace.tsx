import { useEffect, useState, type ReactNode } from 'react';
import { adminApi } from '../lib/api';
import type { CampaignDetail, AssignmentList } from '../types';
import { Badge } from '../components/ui/badge';
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card';
import { Empty, EmptyHeader, EmptyTitle } from '../components/ui/empty';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table';
import { CAMPAIGN_STATE, PHASE, fmtTime } from '../lib/format';

export function CampaignOverview({ id }: { id: string }) {
  const [campaign, setCampaign] = useState<CampaignDetail | null>(null);
  const [assignments, setAssignments] = useState<AssignmentList | null>(null);
  useEffect(() => { Promise.all([adminApi.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`), adminApi.get<AssignmentList>(`/v1/campaigns/${encodeURIComponent(id)}/assignments`)]).then(([c, a]) => { setCampaign(c); setAssignments(a); }); }, [id]);
  if (!campaign) return <WorkspaceLoading title="比赛概览" />;
  const state = CAMPAIGN_STATE[campaign.state];
  return <Workspace title="比赛概览"><div className="flex flex-wrap items-center gap-3"><h2 className="text-2xl font-semibold">{campaign.name}</h2><Badge variant={state.variant}>{state.label}</Badge></div><p className="text-sm text-muted-foreground">{fmtTime(campaign.window_open_at)} 至 {fmtTime(campaign.window_close_at)}</p><div className="grid gap-4 sm:grid-cols-3"><Metric label="就绪环境" value={assignments?.ready_count ?? 0}/><Metric label="异常环境" value={assignments?.failed_count ?? 0}/><Metric label="参赛队伍" value={campaign.teams.length}/></div><Card><CardHeader><CardTitle className="text-base">下一步</CardTitle></CardHeader><CardContent className="grid gap-2 text-sm sm:grid-cols-2"><a className="rounded-lg border p-4 hover:bg-muted" href={`/admin/campaigns/${encodeURIComponent(id)}/participants`}>导入或管理参赛队伍</a><a className="rounded-lg border p-4 hover:bg-muted" href={`/admin/campaigns/${encodeURIComponent(id)}/environments`}>查看环境与异常</a><a className="rounded-lg border p-4 hover:bg-muted" href={`/admin/campaigns/${encodeURIComponent(id)}/access`}>配置参赛准入</a><a className="rounded-lg border p-4 hover:bg-muted" href={`/admin/campaigns/${encodeURIComponent(id)}/challenges`}>检查比赛赛题</a></CardContent></Card></Workspace>;
}

export function ParticipantsView({ id }: { id: string }) { const [data, setData] = useState<CampaignDetail|null>(null); useEffect(()=>{adminApi.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`).then(setData)},[id]); return <Workspace title="参赛队伍"><Card><CardHeader><CardTitle className="text-base">名单</CardTitle></CardHeader><CardContent>{data?.teams.length ? <Table><TableHeader><TableRow><TableHead>队伍</TableHead><TableHead>标识</TableHead></TableRow></TableHeader><TableBody>{data.teams.map(t=><TableRow key={t.id}><TableCell>{t.name || t.id}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{t.id}</TableCell></TableRow>)}</TableBody></Table> : <Empty><EmptyHeader><EmptyTitle>还没有参赛队伍</EmptyTitle></EmptyHeader></Empty>}</CardContent></Card><a className="text-sm text-primary hover:underline" href={`/admin/campaigns/${encodeURIComponent(id)}/participants/import`}>批量导入参加者 →</a></Workspace>; }

export function EnvironmentsView({ id }: { id: string }) { const [data,setData]=useState<AssignmentList|null>(null); useEffect(()=>{adminApi.get<AssignmentList>(`/v1/campaigns/${encodeURIComponent(id)}/assignments`).then(setData)},[id]); return <Workspace title="环境管理"><Card><CardHeader><CardTitle className="text-base">环境状态</CardTitle></CardHeader><CardContent>{data?.assignments.length ? <Table><TableHeader><TableRow><TableHead>队伍</TableHead><TableHead>赛题</TableHead><TableHead>阶段</TableHead><TableHead>结果</TableHead></TableRow></TableHeader><TableBody>{data.assignments.map(a=><TableRow key={a.assignment_id}><TableCell>{a.team_id}</TableCell><TableCell className="font-mono text-xs">{a.scenario_revision_id}</TableCell><TableCell><Badge variant={PHASE[a.phase].variant}>{PHASE[a.phase].label}</Badge></TableCell><TableCell>{a.outcome || '处理中'}</TableCell></TableRow>)}</TableBody></Table> : <Empty><EmptyHeader><EmptyTitle>暂无环境</EmptyTitle></EmptyHeader></Empty>}</CardContent></Card></Workspace>; }

export function CampaignSection({ id, section }: { id: string; section: 'access' | 'challenges' }) {
  const title = section === 'access' ? '参赛准入' : '比赛赛题';
  const description = section === 'access' ? '管理参赛链接、比赛码和队伍接入凭证。' : '查看本场比赛已配置的赛题与披露档位。';
  const [campaign, setCampaign] = useState<CampaignDetail | null>(null);
  useEffect(() => { adminApi.get<CampaignDetail>(`/v1/campaigns/${encodeURIComponent(id)}`).then(setCampaign); }, [id]);
  return <Workspace title={title}><Card><CardHeader><CardTitle className="text-base">{campaign?.name ?? '当前比赛'}</CardTitle><p className="text-sm text-muted-foreground">{description}</p></CardHeader><CardContent>{section === 'access' ? <div className="flex flex-col gap-3 text-sm"><div className="rounded-lg border p-4">比赛码仅在生成时显示。请在准入流程中生成并安全分发。</div><a href={`/admin/campaigns/${encodeURIComponent(id)}/participants`} className="text-primary hover:underline">前往参赛队伍管理 →</a></div> : campaign?.scenarios.length ? <Table><TableHeader><TableRow><TableHead>赛题</TableHead><TableHead>版本</TableHead></TableRow></TableHeader><TableBody>{campaign.scenarios.map(s => <TableRow key={s.revision_id}><TableCell>{s.display_name}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{s.revision_id}</TableCell></TableRow>)}</TableBody></Table> : <Empty><EmptyHeader><EmptyTitle>暂无赛题</EmptyTitle></EmptyHeader></Empty>}</CardContent></Card></Workspace>;
}

function Workspace({title,children}:{title:string;children:ReactNode}) { return <div className="mx-auto flex w-full max-w-6xl flex-col gap-6"><div><h1 className="text-2xl font-semibold tracking-tight">{title}</h1><p className="mt-1 text-sm text-muted-foreground">CyberField 管理工作区</p></div>{children}</div> }
function WorkspaceLoading({title}:{title:string}) { return <Workspace title={title}><div className="rounded-xl border p-8 text-sm text-muted-foreground">正在加载比赛信息…</div></Workspace> }
function Metric({label,value}:{label:string;value:number}) { return <Card><CardContent className="p-5"><div className="text-3xl font-semibold tabular-nums">{value}</div><div className="mt-1 text-sm text-muted-foreground">{label}</div></CardContent></Card> }
