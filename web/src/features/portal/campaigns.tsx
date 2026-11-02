import { Link } from "react-router-dom";
import { ArrowUpRight, Trophy } from "lucide-react";
import { useAuthSession } from "../auth/session";
import { useResource } from "../../hooks/use-resource";
import { api } from "../../lib/api";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Skeleton } from "../../components/ui/skeleton";
import { Alert, AlertTitle, AlertDescription } from "../../components/ui/alert";
import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "../../components/ui/empty";

interface Campaign {
  id: string;
  name: string;
  state: string;
  mode?: string;
  joined: boolean;
  assignment_count: number;
  waiting_for_pairing?: boolean;
}
export function CampaignList({ activeOnly = false }: { activeOnly?: boolean }) {
  const auth = useAuthSession();
  if (auth.loading)
    return <Skeleton className="h-40 w-full" aria-label="正在读取登录状态" />;
  if (auth.error)
    return (
      <Alert>
        <AlertTitle>暂时无法读取登录状态</AlertTitle>
        <AlertDescription>
          <Button variant="outline" onClick={auth.refresh}>
            重试
          </Button>
        </AlertDescription>
      </Alert>
    );
  if (!auth.user)
    return (
      <Empty className="portal-signin">
        <EmptyHeader>
          <EmptyTitle>登录后查看活跃比赛</EmptyTitle>
          <EmptyDescription>
            首次报名需要比赛码，已加入的比赛可直接进入。
          </EmptyDescription>
        </EmptyHeader>
        <Button
          nativeButton={false}
          role="link"
          variant="outline"
          render={<Link to="/auth/continue" />}
        >
          登录 / 报名
          <ArrowUpRight data-icon="inline-end" />
        </Button>
      </Empty>
    );
  if (auth.user.id.startsWith("team:"))
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>已登录队伍</EmptyTitle>
          <EmptyDescription>队伍凭据仅用于当前比赛。</EmptyDescription>
        </EmptyHeader>
        <Button
          nativeButton={false}
          role="link"
          render={
            <Link
              to={
                auth.selected
                  ? `/campaigns/${encodeURIComponent(auth.selected.campaign_id)}/challenges`
                  : "/auth/continue"
              }
            />
          }
        >
          进入队伍比赛
        </Button>
      </Empty>
    );
  if (auth.user.role === "admin" || auth.user.role === "super_admin")
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>前往控制台查看比赛</EmptyTitle>
          <EmptyDescription>当前登录的是管理员账号。</EmptyDescription>
        </EmptyHeader>
        <Button nativeButton={false} role="link" render={<Link to="/admin" />}>
          管理比赛
        </Button>
      </Empty>
    );
  if (auth.user.status === "suspended" || auth.user.status === "pending")
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>
            {auth.user.status === "suspended" ? "账号已暂停" : "账号待审批"}
          </EmptyTitle>
          <EmptyDescription>请联系比赛组织者确认参赛资格。</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  return (
    <AuthenticatedCampaigns
      key={auth.user.id}
      userID={auth.user.id}
      activeOnly={activeOnly}
    />
  );
}
function AuthenticatedCampaigns({
  userID,
  activeOnly,
}: {
  userID: string;
  activeOnly: boolean;
}) {
  const resource = useResource(
    `portal-campaigns:${userID}`,
    () => api.get<{ campaigns: Campaign[] }>("/v1/contestant/campaigns"),
    30000,
  );
  if (resource.pending && !resource.data)
    return <Skeleton className="h-40 w-full" aria-label="正在加载比赛" />;
  if (resource.error)
    return (
      <Alert>
        <AlertTitle>比赛列表暂时无法加载</AlertTitle>
        <AlertDescription>
          <p>请稍后重试。</p>
          <Button variant="outline" onClick={resource.refresh}>
            重试
          </Button>
        </AlertDescription>
      </Alert>
    );
  const campaigns = (resource.data?.campaigns ?? []).filter(
    (c) => !activeOnly || c.state === "open",
  );
  if (!campaigns.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>
            {activeOnly ? "暂无进行中的比赛" : "暂无可参加的比赛"}
          </EmptyTitle>
          <EmptyDescription>
            比赛开放后会显示在这里，请留意组织者通知。
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  const states: Record<string, string> = {
    committed: "待开赛",
    open: "进行中",
    closed: "已结束",
    archived: "已归档",
    draft: "筹备中",
  };
  return (
    <div className="portal-campaign-list">
      {campaigns.slice(0, activeOnly ? 3 : campaigns.length).map((c) => (
        <Link
          className="portal-campaign"
          key={c.id}
          to={`/auth/continue?return_to=${encodeURIComponent(`/campaigns/${encodeURIComponent(c.id)}/challenges`)}`}
        >
          <span className="portal-campaign-icon">
            <Trophy size={18} />
          </span>
          <div>
            <strong>{c.name}</strong>
            <p>
              {c.mode === "adversarial" ? "固定红蓝对局" : "攻击挑战"}
              {c.joined && (
                <>
                  {" "}
                  <span>·</span>已分配 {c.assignment_count} 个环境
                </>
              )}
              {c.waiting_for_pairing
                ? " · 等待配对"
                : c.joined
                  ? " · 已报名"
                  : ""}
            </p>
          </div>
          <Badge variant={c.state === "open" ? "outline" : "secondary"}>
            {states[c.state] ?? c.state}
          </Badge>
          <ArrowUpRight size={15} />
        </Link>
      ))}
    </div>
  );
}
