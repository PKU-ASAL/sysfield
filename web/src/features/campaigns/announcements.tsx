import { useState } from "react";
import { useCampaign } from "./context";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { Page, ResourceState, Blank } from "../../components/page";
import { Card, CardHeader, CardTitle, CardDescription, CardContent } from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { Button } from "../../components/ui/button";
export default function AnnouncementsPage(){const {campaign}=useCampaign();const r=useResource(`announcements:${campaign.id}`,()=>adminApi.get<{announcements:{id:number;title:string;content:string;published_at:string;pinned:boolean}[]}>(`/v1/campaigns/${encodeURIComponent(campaign.id)}/announcements`));const [title,setTitle]=useState("");const [content,setContent]=useState("");return <Page title="比赛公告" description="发布本场比赛参赛队伍可见的公告。"><Card><CardHeader><CardTitle>发布公告</CardTitle></CardHeader><CardContent className="flex flex-col gap-3"><Input placeholder="公告标题" value={title} onChange={e=>setTitle(e.target.value)}/><Textarea placeholder="公告内容" value={content} onChange={e=>setContent(e.target.value)}/><Button className="w-fit" onClick={async()=>{await adminApi.post(`/v1/campaigns/${encodeURIComponent(campaign.id)}/announcements`,{title,content});setTitle("");setContent("");r.refresh()}}>发布</Button></CardContent></Card><ResourceState resource={r}>{r.data?.announcements.length?r.data.announcements.map(a=><Card key={a.id}><CardHeader><CardTitle>{a.title}</CardTitle><CardDescription>{new Date(a.published_at).toLocaleString("zh-CN")}{a.pinned?" · 置顶":""}</CardDescription></CardHeader><CardContent className="whitespace-pre-wrap">{a.content}</CardContent></Card>):<Blank title="暂无公告"/>}</ResourceState></Page>}
