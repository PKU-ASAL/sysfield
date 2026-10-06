import { useState } from "react";
import { useCampaign } from "./context";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import {
  Page,
  ResourceState,
  Blank,
  Failure,
  Refresh,
} from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { Button } from "../../components/ui/button";
import { Field, FieldLabel } from "../../components/ui/field";
import { Badge } from "../../components/ui/badge";
import { notify } from "../../lib/notify";

export interface Announcement {
  id: number;
  title: string;
  content: string;
  published_at: string;
  pinned: boolean;
  archived_at?: string | null;
}
export function AnnouncementList({ items }: { items: Announcement[] }) {
  return items.length ? (
    <div className="flex flex-col gap-3">
      {items.map((a) => (
        <Card key={a.id} size="sm">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              {a.pinned && <Badge variant="secondary">置顶</Badge>}
              {a.title}
              {a.archived_at && <Badge variant="outline">已归档</Badge>}
            </CardTitle>
            <CardDescription>
              <time dateTime={a.published_at}>
                {new Date(a.published_at).toLocaleString("zh-CN")}
              </time>
            </CardDescription>
          </CardHeader>
          <CardContent className="whitespace-pre-wrap break-words">
            {a.content}
          </CardContent>
        </Card>
      ))}
    </div>
  ) : (
    <Blank title="暂无公告" description="管理员发布的比赛通知将在这里显示。" />
  );
}
export default function AnnouncementsPage() {
  const { campaign } = useCampaign();
  const r = useResource(`announcements:${campaign.id}`, () =>
    adminApi.get<{ announcements: Announcement[] }>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/announcements`,
    ),
  );
  const [title, setTitle] = useState("");
  const [content, setContent] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  return (
    <Page
      title="比赛公告"
      description="发布本场比赛所有参赛队伍可见的通知。"
      actions={<Refresh resource={r} />}
    >
      <Card>
        <CardHeader>
          <CardTitle>发布公告</CardTitle>
          <CardDescription>
            发布成功后，选手公告页和赛题首页会显示该通知。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-col gap-3"
            onSubmit={async (e) => {
              e.preventDefault();
              setPending(true);
              setError(undefined);
              try {
                await adminApi.post(
                  `/v1/campaigns/${encodeURIComponent(campaign.id)}/announcements`,
                  { title: title.trim(), content: content.trim() },
                );
                setTitle("");
                setContent("");
                r.refresh();
                notify("公告已发布");
              } catch (e) {
                setError(e instanceof Error ? e : new Error(String(e)));
              } finally {
                setPending(false);
              }
            }}
          >
            <Field>
              <FieldLabel htmlFor="announcement-title">公告标题</FieldLabel>
              <Input
                id="announcement-title"
                required
                maxLength={200}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                disabled={pending}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="announcement-content">公告内容</FieldLabel>
              <Textarea
                id="announcement-content"
                required
                maxLength={6000}
                value={content}
                onChange={(e) => setContent(e.target.value)}
                disabled={pending}
              />
            </Field>
            {error && <Failure error={error} />}
            <Button
              type="submit"
              className="w-fit"
              disabled={pending || !title.trim() || !content.trim()}
            >
              {pending ? "发布中…" : "发布公告"}
            </Button>
          </form>
        </CardContent>
      </Card>
      <ResourceState resource={r}>
        <AnnouncementList items={r.data?.announcements ?? []} />
      </ResourceState>
    </Page>
  );
}
