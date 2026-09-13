import { useEffect, useState } from "react";
import { adminApi as api } from "../lib/api";
import type { CampaignList } from "../types";
import { CAMPAIGN_STATE, fmtTime } from "../lib/format";
import { notify } from "../lib/notify";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { Empty, EmptyHeader, EmptyTitle } from "../components/ui/empty";
import { Skeleton } from "../components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";

export default function CampaignsView({ onOpenDetail }: { onOpenDetail: (id: string) => void }) {
  const [campaigns, setCampaigns] = useState<CampaignList["campaigns"]>([]);
  const [loading, setLoading] = useState(true);

  async function load() {
    try {
      const data = await api.get<CampaignList>("/v1/campaigns");
      setCampaigns(data.campaigns || []);
    } catch (e) {
      notify(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    load();
  }, []);

  async function act(id: string, action: "open" | "archive") {
    try {
      await api.post(`/v1/campaigns/${encodeURIComponent(id)}/${action}`);
      notify(action === "open" ? `已开赛 ${id}` : `已归档 ${id}`);
      load();
    } catch (e) {
      notify(`${action} 失败: ${e instanceof Error ? e.message : String(e)}`, "error");
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>比赛列表</CardTitle>
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">共 {campaigns.length} 场</span>
          <Button size="sm" variant="outline" onClick={load}>
            刷新
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {loading ? (
          <div className="flex flex-col gap-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </div>
        ) : campaigns.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>还没有比赛，点「建赛」开始</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>ID</TableHead>
                <TableHead>名称</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>披露档位</TableHead>
                <TableHead>开赛窗口</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {campaigns.map((c) => {
                const st = CAMPAIGN_STATE[c.state];
                return (
                  <TableRow key={c.id}>
                    <TableCell className="font-mono text-xs text-muted-foreground">{c.id}</TableCell>
                    <TableCell>{c.name}</TableCell>
                    <TableCell>
                      <Badge variant={st.variant}>{st.label}</Badge>
                    </TableCell>
                    <TableCell>{c.disclosure || "low"}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {fmtTime(c.window_open_at)} → {fmtTime(c.window_close_at)}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right">
                      <Button size="sm" variant="outline" onClick={() => onOpenDetail(c.id)}>
                        详情
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        className="ml-1"
                        disabled={c.state !== "committed"}
                        onClick={() => act(c.id, "open")}
                      >
                        开赛
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        className="ml-1"
                        disabled={!(c.state === "open" || c.state === "committed")}
                        onClick={() => act(c.id, "archive")}
                      >
                        归档
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}
