import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
} from "../../components/ui/dropdown-menu";
import { useState } from "react";
import { useParams } from "react-router-dom";
import { ArrowRight, Download } from "lucide-react";
import { api, withToken } from "../../lib/api";
import type {
  AssignmentSummary,
  CampaignDetail,
  ContestantMe,
  ContestantPackage,
  ContestantScore,
  ScenarioDetail,
} from "../../types";
import { PHASE } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import {
  Page,
  ResourceState,
  LinkButton,
  Blank,
  Confirm,
  Failure,
  NotFound,
} from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { notify } from "../../lib/notify";

function taskPath(me: ContestantMe, id: string) {
  return `/campaigns/${encodeURIComponent(me.campaign_id)}/challenges/${encodeURIComponent(id)}`;
}
function PhaseBadge({ assignment }: { assignment: AssignmentSummary }) {
  const state = PHASE[assignment.phase];
  return (
    <Badge variant={state?.variant ?? "secondary"}>
      {state?.label ?? assignment.phase}
    </Badge>
  );
}

export function ContestantChallenges({
  me,
  token,
}: {
  me: ContestantMe;
  token: string;
}) {
  const campaign = useResource(`contestant-campaign:${me.campaign_id}`, () =>
    api.get<CampaignDetail>(
      `/v1/campaigns/${encodeURIComponent(me.campaign_id)}`,
    ),
  );
  const active = me.assignments.find((a) => a.active);
  const name = (assignment: AssignmentSummary) =>
    campaign.data?.scenarios.find(
      (s) => s.revision_id === assignment.scenario_revision_id,
    )?.display_name || assignment.scenario_revision_id;
  return (
    <Page
      title="赛题"
      description={`${campaign.data?.name || me.campaign_id} · ${me.name}`}
      actions={<PersonalScore token={token} />}
    >
      {active && (
        <Card>
          <CardHeader>
            <CardTitle>当前赛题</CardTitle>
            <CardDescription>{name(active)}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center justify-between gap-4">
            <PhaseBadge assignment={active} />
            <LinkButton to={taskPath(me, active.assignment_id)}>
              继续当前赛题
              <ArrowRight data-icon="inline-end" />
            </LinkButton>
          </CardContent>
        </Card>
      )}
      {me.assignments.length ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {me.assignments.map((a) => (
            <Card key={a.assignment_id}>
              <CardHeader>
                <CardTitle>
                  <span className="break-all">{name(a)}</span>
                </CardTitle>
                <CardDescription>
                  {a.active ? "当前活跃赛题" : "进入后可查看题面与切换环境"}
                </CardDescription>
              </CardHeader>
              <CardContent className="flex items-center justify-between gap-4">
                <PhaseBadge assignment={a} />
                <LinkButton
                  variant="outline"
                  to={taskPath(me, a.assignment_id)}
                >
                  查看赛题
                </LinkButton>
              </CardContent>
            </Card>
          ))}
        </div>
      ) : (
        <Blank
          title="暂无赛题"
          description="管理员分配赛题后，将在这里显示。"
        />
      )}
    </Page>
  );
}

export function ContestantTask({
  me,
  token,
  refresh,
}: {
  me: ContestantMe;
  token: string;
  refresh: () => void;
}) {
  const { assignmentId = "" } = useParams();
  const assignment = me.assignments.find(
    (a) => a.assignment_id === assignmentId,
  );
  return assignment ? (
    <Task
      key={assignmentId}
      me={me}
      assignment={assignment}
      token={token}
      refresh={refresh}
    />
  ) : (
    <NotFound
      to={`/campaigns/${encodeURIComponent(me.campaign_id)}/challenges`}
    />
  );
}

function Task({
  me,
  assignment,
  token,
  refresh,
}: {
  me: ContestantMe;
  assignment: AssignmentSummary;
  token: string;
  refresh: () => void;
}) {
  const detail = useResource(`task:${assignment.scenario_revision_id}`, () =>
    api.get<ScenarioDetail>(
      `/v1/scenarios/${encodeURIComponent(assignment.scenario_revision_id)}`,
    ),
  );
  const campaign = useResource(
    `task-campaign:${me.campaign_id}`,
    () =>
      api.get<CampaignDetail>(
        `/v1/campaigns/${encodeURIComponent(me.campaign_id)}`,
      ),
    15000,
  );
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const currentCampaign = campaign.data;
  const now = Date.now();
  const accessUnavailable = !currentCampaign
    ? "正在读取比赛状态，请稍候。"
    : currentCampaign.state !== "open"
      ? "比赛尚未开放接入，请联系管理员开赛。"
      : now < Date.parse(currentCampaign.window_open_at)
        ? "尚未到比赛开始时间，开始后可下载接入配置。"
        : now >= Date.parse(currentCampaign.window_close_at)
          ? "比赛时间已结束，无法领取新的接入配置。"
          : null;
  const disclosure = campaign.data?.disclosure;
  const task =
    detail.data &&
    (disclosure === "high"
      ? detail.data.task_high
      : disclosure === "mid"
        ? detail.data.task_mid
        : disclosure === "low"
          ? detail.data.task_low
          : undefined);
  async function download(kind: "wg" | "agents" | "zip") {
    setPending(true);
    setError(undefined);
    try {
      const result = await withToken(token).post<ContestantPackage>(
        `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}/package`,
      );
      const content =
        kind === "zip"
          ? Uint8Array.from(atob(result.bundle_zip_base64 || ""), (c) =>
              c.charCodeAt(0),
            )
          : kind === "agents"
            ? result.agents_md
            : result.wireguard_config;
      if (!content) throw new Error("接入包内容缺失，请重试");
      const url = URL.createObjectURL(
        new Blob([content], {
          type: kind === "zip" ? "application/zip" : "text/plain;charset=utf-8",
        }),
      );
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download =
        kind === "zip"
          ? "access-package.zip"
          : kind === "agents"
            ? "AGENTS.md"
            : "wg0.conf";
      anchor.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      notify("下载已开始");
    } catch (error) {
      setError(error instanceof Error ? error : new Error(String(error)));
    } finally {
      setPending(false);
    }
  }
  return (
    <Page
      title={detail.data?.name || "赛题工作区"}
      actions={
        <LinkButton
          variant="outline"
          to={`/campaigns/${encodeURIComponent(me.campaign_id)}/challenges`}
        >
          返回赛题
        </LinkButton>
      }
    >
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card className="order-last lg:order-first">
          <CardHeader>
            <CardTitle>题面</CardTitle>
            <CardDescription>{detail.data?.description}</CardDescription>
          </CardHeader>
          <CardContent>
            <ResourceState resource={detail}>
              <ResourceState resource={campaign}>
                <div className="whitespace-pre-wrap break-words text-sm leading-7">
                  {task || "该题暂无题面。"}
                </div>
              </ResourceState>
            </ResourceState>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>环境与接入</CardTitle>
            <CardDescription>
              切换赛题会停用当前活跃环境的接入。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <PhaseBadge assignment={assignment} />
            {assignment.active ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      disabled={
                        pending ||
                        assignment.phase !== "ready" ||
                        !!accessUnavailable
                      }
                    />
                  }
                >
                  <Download data-icon="inline-start" />
                  {pending ? "正在下载…" : "下载接入配置"}
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => download("wg")}>
                      WireGuard 配置 · wg0.conf
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => download("agents")}>
                      赛题任务 · AGENTS.md
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => download("zip")}>
                      全部打包 · ZIP
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : (
              <Confirm
                label="切换到此题"
                title="切换当前赛题？"
                description="原赛题的接入将停止，新环境准备完成后可下载配置。"
                action={async () => {
                  await withToken(token).post(
                    `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}/activate`,
                  );
                  notify("切换已受理，正在更新环境状态");
                  refresh();
                }}
              />
            )}
            {assignment.active && accessUnavailable && (
              <p className="text-sm text-muted-foreground">
                {accessUnavailable}
              </p>
            )}
            {assignment.active && assignment.phase !== "ready" && (
              <p className="text-sm text-muted-foreground">
                环境尚未就绪，状态会自动更新。
              </p>
            )}
            {error && <Failure error={error} />}
          </CardContent>
        </Card>
      </div>
    </Page>
  );
}

function PersonalScore({ token }: { token: string }) {
  const score = useResource(`personal-score:${token}`, () =>
    withToken(token).get<ContestantScore>("/v1/contestant/scores"),
  );
  if (score.error)
    return (
      <Button
        variant="outline"
        onClick={score.refresh}
        disabled={score.pending}
      >
        成绩暂不可用 · 重试
      </Button>
    );
  return (
    <Badge variant="secondary">
      {score.data
        ? `我的积分 ${score.data.score} · 全局名次 ${score.data.pos || "暂无"}`
        : "成绩加载中…"}
    </Badge>
  );
}
