import { UserError } from "../../lib/errors";
import { ResetRequests } from "../environments/reset-requests";
import { EnvironmentStatus } from "./environment-status";
import { LockedChallenge, releaseMessage } from "./release-status";
import { SubmissionStatus } from "./submission-status";
import { ChallengeRoadmap } from "./challenge-roadmap";
import { AgentCredentials } from "./agent-credentials";
import { useState } from "react";
import { Navigate, useParams } from "react-router-dom";
import {
  ArrowRight,
  Download,
  FileText,
  ShieldCheck,
  BookOpen,
  Archive,
  KeyRound,
} from "lucide-react";
import { api } from "../../lib/api";
import type {
  AssignmentSummary,
  CampaignDetail,
  ContestantMe,
  ContestantPackage,
  ContestantScore,
  ScenarioDetail,
} from "../../types";
import { PHASE, scenarioName } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import {
  Page,
  ResourceState,
  LinkButton,
  Blank,
  Confirm,
  Failure,
} from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
  CardFooter,
  CardAction,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { notify } from "../../lib/notify";

export function seatPath(me: ContestantMe, assignment: AssignmentSummary) {
  const view = assignment.seat_role === "blue" ? "observations" : "challenges";
  return `/campaigns/${encodeURIComponent(me.campaign_id)}/${view}/${encodeURIComponent(assignment.assignment_id)}`;
}
function PhaseBadge({ assignment }: { assignment: AssignmentSummary }) {
  const state = PHASE[assignment.phase];
  return (
    <Badge variant={state?.variant ?? "secondary"}>
      {state?.label ?? assignment.phase}
    </Badge>
  );
}

export function ContestantChallenges({ me }: { me: ContestantMe }) {
  const campaign = useResource(
    `contestant-campaign:${me.campaign_id}`,
    () =>
      api.get<CampaignDetail>(
        `/v1/campaigns/${encodeURIComponent(me.campaign_id)}`,
      ),
    15000,
  );
  const assignments = me.assignments.filter((a) => !a.retired);
  const active = assignments.filter(
    (a) => a.active && a.release?.available !== false && a.seat_role === "red",
  );
  const announcements = useResource(
    `contestant-announcements:${me.campaign_id}`,
    () =>
      api.get<{
        announcements: {
          id: number;
          title: string;
          content: string;
          published_at: string;
          pinned: boolean;
        }[];
      }>(
        `/v1/contestant/campaigns/${encodeURIComponent(me.campaign_id)}/announcements`,
      ),
    30000,
  );
  const name = (assignment: AssignmentSummary) =>
    scenarioName(campaign.data, assignment.scenario_revision_id);
  return (
    <Page
      title="我的对局"
      description={`${campaign.data?.name || me.campaign_id} · ${me.name}`}
      actions={
        assignments.some((assignment) => assignment.seat_role === "red") ? (
          <PersonalScore
            key={`${me.campaign_id}:${me.team_id}`}
            campaignId={me.campaign_id}
            teamId={me.team_id}
          />
        ) : undefined
      }
    >
      <ResourceState resource={announcements}>
        <Card size="sm">
          <CardHeader>
            <CardTitle>比赛公告</CardTitle>
            <CardAction>
              <LinkButton
                variant="ghost"
                to={`/campaigns/${encodeURIComponent(me.campaign_id)}/announcements`}
              >
                全部公告
              </LinkButton>
            </CardAction>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {(announcements.data?.announcements ?? []).length ? (
              announcements.data!.announcements.slice(0, 3).map((a) => (
                <div key={a.id}>
                  <p className="font-medium">
                    {a.pinned && "置顶 · "}
                    {a.title}
                  </p>
                  <p className="line-clamp-2 whitespace-pre-wrap text-sm text-muted-foreground">
                    {a.content}
                  </p>
                </div>
              ))
            ) : (
              <p className="text-sm text-muted-foreground">暂无公告</p>
            )}
          </CardContent>
        </Card>
      </ResourceState>
      {active.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>当前活跃赛题</CardTitle>
          </CardHeader>
          <CardContent className="divide-y">
            {active.map((assignment) => (
              <div
                key={assignment.assignment_id}
                className="flex flex-wrap items-center gap-3 py-2 first:pt-0 last:pb-0"
              >
                <span className="min-w-0 flex-1 break-words font-medium">
                  {name(assignment)}
                </span>
                <PhaseBadge assignment={assignment} />
                <LinkButton to={seatPath(me, assignment)}>
                  继续当前赛题
                  <ArrowRight data-icon="inline-end" />
                </LinkButton>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      {campaign.error && (
        <Failure error={campaign.error} retry={campaign.refresh} />
      )}
      {assignments.length ? (
        <ChallengeRoadmap
          key={`${me.campaign_id}:${me.team_id}`}
          me={me}
          campaign={campaign.error ? undefined : campaign.data}
          hrefFor={(assignment) => seatPath(me, assignment)}
        >
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {assignments.map((a) => (
              <Card key={a.assignment_id}>
                <CardHeader>
                  <CardTitle>
                    <span className="break-all">{name(a)}</span>
                  </CardTitle>
                  <CardDescription>
                    <span className="block">
                      红队：{a.red_team_name || a.red_team_id || "身份待更新"} ·
                      环境 {a.assignment_id} · G{a.generation ?? 0}
                    </span>
                    {a.release?.available === false
                      ? releaseMessage(a)
                      : a.seat_role === "blue"
                        ? "蓝队席位 · 只读观测"
                        : a.active
                          ? "红队席位 · 当前活跃赛题"
                          : "红队席位 · 可切换环境"}
                  </CardDescription>
                </CardHeader>
                <CardContent className="flex items-center justify-between gap-4">
                  <PhaseBadge assignment={a} />
                  <LinkButton variant="outline" to={seatPath(me, a)}>
                    {a.seat_role === "blue" ? "查看观测" : "查看赛题"}
                  </LinkButton>
                </CardContent>
              </Card>
            ))}
          </div>
        </ChallengeRoadmap>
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
  refresh,
}: {
  me: ContestantMe;
  refresh: () => void;
}) {
  const { assignmentId = "" } = useParams();
  const assignment = me.assignments.find(
    (a) => a.assignment_id === assignmentId && !a.retired,
  );
  if (assignment?.seat_role === "blue") {
    return <Navigate replace to={seatPath(me, assignment)} />;
  }
  if (assignment?.seat_role !== "red") {
    return (
      <Blank
        title="没有参赛席位"
        description="当前身份不能访问这个对局的赛题。"
      />
    );
  }
  if (assignment.release?.available === false)
    return <LockedChallenge assignment={assignment} me={me} />;
  return (
    <Task
      key={`${me.campaign_id}:${me.team_id}:${assignmentId}`}
      me={me}
      assignment={assignment}
      refresh={refresh}
    />
  );
}

function Task({
  me,
  assignment,
  refresh,
}: {
  me: ContestantMe;
  assignment: AssignmentSummary;
  refresh: () => void;
}) {
  const detail = useResource(
    `task:${me.campaign_id}:${me.team_id}:${assignment.assignment_id}`,
    () =>
      api.get<ScenarioDetail>(
        `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}/scenario`,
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
      ? detail.data.task_high || detail.data.task_low
      : disclosure === "mid"
        ? detail.data.task_mid || detail.data.task_low
        : disclosure === "low"
          ? detail.data.task_low
          : undefined);
  async function download(
    kind: "wg" | "agents" | "wireguard-skill" | "flag-skill" | "zip",
  ) {
    setPending(true);
    setError(undefined);
    try {
      const endpoint = `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}`;
      await api.post(`${endpoint}/provision`);
      const result = await api.get<ContestantPackage>(`${endpoint}/package`);
      const content =
        kind === "zip"
          ? Uint8Array.from(atob(result.bundle_zip_base64 || ""), (c) =>
              c.charCodeAt(0),
            )
          : kind === "agents"
            ? result.agents_md
            : kind === "wireguard-skill"
              ? result.wireguard_skill_md
              : kind === "flag-skill"
                ? result.flag_skill_md
                : result.wireguard_config;
      if (!content) throw new UserError("接入包内容缺失，请重试");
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
            : kind === "wireguard-skill"
              ? "sysfield-wireguard-SKILL.md"
              : kind === "flag-skill"
                ? "sysfield-submit-flag-SKILL.md"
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
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader>
            <CardTitle>赛题任务</CardTitle>
            <CardDescription>
              阅读任务目标，在授权环境内完成探索与验证。
            </CardDescription>
            <CardAction>
              <Badge variant="outline">
                {disclosure === "high"
                  ? "详细提示"
                  : disclosure === "mid"
                    ? "适量提示"
                    : "基础提示"}
              </Badge>
            </CardAction>
          </CardHeader>
          <CardContent>
            <ResourceState resource={detail}>
              <ResourceState resource={campaign}>
                <div className="whitespace-pre-wrap break-words text-sm leading-7">
                  {task || detail.data?.description || "该题暂无题面。"}
                </div>
              </ResourceState>
            </ResourceState>
          </CardContent>
          <CardFooter>
            <p className="text-xs text-muted-foreground">
              需要交给 Agent 执行时，可下载 AGENTS.md 和技能文档。
            </p>
          </CardFooter>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>环境与接入</CardTitle>
            <CardDescription>
              通过 WireGuard 连接本队专属环境。导入 wg0.conf
              后启用隧道，按题面访问目标；切题后请重新下载配置。
            </CardDescription>
            <CardAction>
              <PhaseBadge assignment={assignment} />
            </CardAction>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <ul aria-label="接入文件清单" className="flex flex-col divide-y">
              {[
                {
                  name: "wg0.conf",
                  description: "WireGuard 隧道配置，用于连接赛题网络",
                  icon: ShieldCheck,
                },
                {
                  name: "AGENTS.md",
                  description: "当前赛题任务与 Agent 执行说明",
                  icon: FileText,
                },
                {
                  name: "WireGuard skill",
                  description: "连接、检查和断开隧道的操作指引",
                  icon: BookOpen,
                },
                {
                  name: ".env",
                  description:
                    "提交 flag 所需的地址与凭据，仅包含在 ZIP 中",
                  icon: KeyRound,
                },
                {
                  name: "提交 flag skill",
                  description: "提交接口、身份验证与结果处理指引",
                  icon: BookOpen,
                },
              ].map((file) => (
                <li
                  key={file.name}
                  className="flex items-start gap-3 py-3 first:pt-0 last:pb-0"
                >
                  <file.icon
                    className="mt-0.5 size-4 shrink-0 text-muted-foreground"
                    aria-hidden="true"
                  />
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{file.name}</p>
                    <p className="mt-1 text-xs leading-5 text-muted-foreground">
                      {file.description}
                    </p>
                  </div>
                </li>
              ))}
            </ul>
            <AgentCredentials
              key={assignment.assignment_id}
              assignmentId={assignment.assignment_id}
              disabled={
                !!accessUnavailable ||
                !assignment.active ||
                assignment.phase !== "ready" ||
                !!assignment.admin_paused ||
                !!assignment.suspend_pending
              }
            />
            {assignment.admin_paused && (
              <p role="status">环境已被管理员暂停，必须由管理员恢复。</p>
            )}
            {!assignment.active &&
              !assignment.admin_paused &&
              !assignment.suspend_pending && (
                <Confirm
                  label="切换到此题"
                  title="切换当前赛题？"
                  description="原赛题的接入将停止，新环境准备完成后可下载配置。"
                  action={async () => {
                    await api.post(
                      `/v1/contestant/assignments/${encodeURIComponent(assignment.assignment_id)}/activate`,
                    );
                    notify("切换已受理，正在更新环境状态");
                    refresh();
                  }}
                />
              )}
            {accessUnavailable && (
              <p className="text-sm text-muted-foreground">
                {accessUnavailable}
              </p>
            )}
            <EnvironmentStatus assignment={assignment} />
            {error && <Failure error={error} />}
          </CardContent>
          <CardFooter className="flex flex-col items-stretch gap-3">
            <div
              role="group"
              aria-label="下载接入文件"
              className="flex flex-wrap gap-2"
            >
              {(
                [
                  ["wg", "WireGuard 配置"],
                  ["agents", "AGENTS.md"],
                  ["wireguard-skill", "WireGuard skill"],
                  ["flag-skill", "提交 flag skill"],
                ] as const
              ).map(([kind, label]) => (
                <Button
                  key={kind}
                  size="sm"
                  variant="outline"
                  disabled={
                    pending ||
                    !assignment.active ||
                    assignment.phase !== "ready" ||
                    !!accessUnavailable
                  }
                  onClick={() => download(kind)}
                  aria-label={`下载 ${label}`}
                >
                  <Download data-icon="inline-start" />
                  {label}
                </Button>
              ))}
              <Button
                size="sm"
                disabled={
                  pending ||
                  !assignment.active ||
                  assignment.phase !== "ready" ||
                  !!accessUnavailable
                }
                onClick={() => download("zip")}
              >
                <Archive data-icon="inline-start" />
                全部打包 · ZIP
              </Button>
            </div>
            <p className="text-xs text-muted-foreground" role="status">
              {pending
                ? "正在准备下载，请稍候…"
                : "首次使用建议下载 ZIP，包含全部配置、文档和 .env 凭据。请妥善保管接入凭证。"}
            </p>
          </CardFooter>
        </Card>
      </div>
      <SubmissionStatus
        key={assignment.assignment_id}
        assignmentId={assignment.assignment_id}
      />
      <ResetRequests
        key={`reset:${assignment.assignment_id}`}
        assignmentId={assignment.assignment_id}
        canApprove={false}
      />
    </Page>
  );
}

function PersonalScore({
  campaignId,
  teamId,
}: {
  campaignId: string;
  teamId: string;
}) {
  const score = useResource(
    `personal-score:${campaignId}:${teamId}`,
    () => api.get<ContestantScore>("/v1/contestant/scores"),
    15000,
  );
  if (score.error)
    return (
      <Button
        variant="outline"
        onClick={score.refresh}
        disabled={score.refreshing}
      >
        成绩暂不可用 · 重试
      </Button>
    );
  return (
    <Badge variant="secondary">
      {score.data
        ? `我的积分 ${score.data.score} · 比赛名次 ${score.data.pos || "暂无"}`
        : "成绩加载中…"}
    </Badge>
  );
}
