import { useState } from "react";
import { ChevronDown, Plus } from "lucide-react";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { MatchScenarioAddDialog } from "../campaigns/adversarial-scenario-dialog";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import { notify } from "../../lib/notify";
import { shortRev, scenarioName, matchLabel } from "../../lib/format";
import { Page, ResourceState, Blank, LinkButton } from "../../components/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "../../components/ui/select";
import type {
  AssignmentList,
  MatchEnvironment,
  MatchSummary,
  MatchList,
} from "../../types";

function environmentStatus(
  assignment: AssignmentList["assignments"][number] | undefined,
  pending: boolean,
  error: Error | undefined,
) {
  if (!assignment) {
    if (error) return "状态不可用";
    return pending ? "加载中" : "未创建";
  }
  if (assignment.phase === "queued") return "等待激活";
  if (assignment.active && assignment.phase === "ready") return "就绪";
  if (assignment.phase === "failed") return "失败";
  if (assignment.outcome === "destroyed") return "已回收";
  if (!assignment.active) return "已暂停";
  return "准备中";
}

export function MatchesPage() {
  const { campaign, refresh } = useCampaign();
  const editable = ["committed", "open"].includes(campaign.state);
  const [addingTo, setAddingTo] = useState("");
  const [expanded, setExpanded] = useState("");
  const [showCreate, setShowCreate] = useState(false);
  const [redTeam, setRedTeam] = useState("");
  const [blueTeam, setBlueTeam] = useState("");
  const [revisions, setRevisions] = useState<string[]>([]);
  const [observerGroup, setObserverGroup] = useState("");
  const [observerTeam, setObserverTeam] = useState("");
  const [pending, setPending] = useState(false);
  const groups = useResource(
    `matches:${campaign.id}`,
    () =>
      adminApi.get<MatchList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
      ),
    15000,
  );
  const assignments = useResource(
    `matches-assignments:${campaign.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/assignments`,
      ),
    15000,
  );
  const assignmentByID = new Map(
    assignments.data?.assignments.map((assignment) => [
      assignment.assignment_id,
      assignment,
    ]) ?? [],
  );
  const teamOptions = campaign.teams.map((team) => ({
    value: team.id,
    label: team.name || team.id,
  }));
  const blueChoices = campaign.teams.filter((team) => team.id !== redTeam);
  const revisionsInCampaign = new Set(
    campaign.scenarios.map((s) => s.revision_id),
  );
  const isRetired = (environment: MatchEnvironment) =>
    environment.retired ||
    !revisionsInCampaign.has(environment.scenario_revision_id) ||
    assignmentByID.get(environment.assignment_id)?.retired;
  const assignedRevisions = new Set(
    groups.data?.matches
      ?.filter((group) => group.red_team_id === redTeam)
      .flatMap((group) =>
        group.environments
          .filter((environment) => !isRetired(environment))
          .map((environment) => environment.scenario_revision_id),
      ) ?? [],
  );

  const existingPair = groups.data?.matches?.find(
    (group) => group.red_team_id === redTeam && group.blue_team_id === blueTeam,
  );
  const addingMatch = groups.data?.matches?.find(
    (group) => group.id === addingTo,
  );

  async function createPairing() {
    if (existingPair || !editable) return;
    setPending(true);
    try {
      await adminApi.post(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
        {
          red_team_id: redTeam,
          blue_team_id: blueTeam,
          revision_ids: revisions,
        },
      );
      notify("对局已创建");
      groups.refresh();
      assignments.refresh();
      setShowCreate(false);
      setRedTeam("");
      setBlueTeam("");
    } catch (error) {
      notify(
        error instanceof Error ? error : new Error(String(error)),
        "error",
      );
    } finally {
      setPending(false);
    }
  }

  async function saveObserver(groupID: string, teamID: string) {
    setPending(true);
    try {
      const path = `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches/${encodeURIComponent(groupID)}/observer`;
      if (teamID) await adminApi.post(path, { blue_team_id: teamID });
      else await adminApi.del(path);
      notify(teamID ? "蓝队观测权限已更新" : "蓝队观测权限已撤销");
      groups.refresh();
      setObserverGroup("");
    } catch (error) {
      notify(
        error instanceof Error ? error : new Error(String(error)),
        "error",
      );
    } finally {
      setPending(false);
    }
  }

  function teamName(id: string) {
    return campaign.teams.find((team) => team.id === id)?.name || id;
  }

  return (
    <Page
      title="对局"
      description={
        campaign.mode === "adversarial"
          ? "固定红蓝配对及其赛题环境。"
          : "每支红队的赛题环境与蓝队观测授权。"
      }
      actions={
        campaign.mode === "adversarial" ? (
          <Button
            disabled={!editable || groups.pending || !!groups.error}
            onClick={() => {
              setRedTeam("");
              setBlueTeam("");
              setShowCreate((current) => !current);
              setRevisions(
                campaign.scenarios.map((scenario) => scenario.revision_id),
              );
            }}
          >
            <Plus data-icon="inline-start" />
            {showCreate ? "取消创建" : "新建对局"}
          </Button>
        ) : undefined
      }
    >
      {showCreate && editable && campaign.mode === "adversarial" && (
        <section
          className="flex flex-col gap-4 border-y py-4"
          aria-label="新建对局"
        >
          <div className="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex min-w-0 flex-col gap-1 text-sm">
              红队
              <Select
                items={teamOptions}
                value={redTeam}
                onValueChange={(value) => {
                  setRedTeam(value ?? "");
                  if (value === blueTeam) setBlueTeam("");
                  const used = new Set(
                    groups.data?.matches
                      ?.filter((group) => group.red_team_id === value)
                      .flatMap((group) =>
                        group.environments
                          .filter((environment) => !isRetired(environment))
                          .map(
                            (environment) => environment.scenario_revision_id,
                          ),
                      ) ?? [],
                  );
                  setRevisions(
                    campaign.scenarios
                      .filter((scenario) => !used.has(scenario.revision_id))
                      .map((scenario) => scenario.revision_id),
                  );
                }}
              >
                <SelectTrigger className="w-full min-w-0">
                  <SelectValue placeholder="选择红队" />
                </SelectTrigger>
                <SelectContent>
                  {campaign.teams.map((team) => (
                    <SelectItem key={team.id} value={team.id}>
                      {team.name || team.id}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </label>
            <label className="flex min-w-0 flex-col gap-1 text-sm">
              蓝队
              <Select
                items={teamOptions.filter((team) => team.value !== redTeam)}
                value={blueTeam}
                onValueChange={(value) => setBlueTeam(value ?? "")}
              >
                <SelectTrigger
                  className="w-full min-w-0"
                  disabled={blueChoices.length === 0}
                >
                  <SelectValue placeholder="选择蓝队" />
                </SelectTrigger>
                <SelectContent>
                  {blueChoices.map((team) => (
                    <SelectItem key={team.id} value={team.id}>
                      {team.name || team.id}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </label>
          </div>
          {blueChoices.length === 0 && (
            <p className="text-sm text-muted-foreground">
              无可选择的蓝队，请先添加另一支队伍
            </p>
          )}
          {existingPair && (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span>该配对已有对局</span>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setExpanded(existingPair.id);
                  setAddingTo(existingPair.id);
                  setShowCreate(false);
                }}
              >
                前往添加赛题
              </Button>
            </div>
          )}
          {!existingPair && (
            <fieldset className="min-w-0">
              <legend className="mb-2 text-sm font-medium">赛题</legend>
              <div className="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-2">
                {campaign.scenarios.map((scenario) => (
                  <label
                    key={scenario.revision_id}
                    className="flex min-w-0 items-start gap-2 border p-2 text-sm"
                  >
                    <Checkbox
                      checked={revisions.includes(scenario.revision_id)}
                      disabled={assignedRevisions.has(scenario.revision_id)}
                      onCheckedChange={(checked) =>
                        setRevisions((current) =>
                          checked
                            ? [...current, scenario.revision_id]
                            : current.filter(
                                (revision) => revision !== scenario.revision_id,
                              ),
                        )
                      }
                    />
                    <span className="min-w-0 break-words">
                      {scenario.display_name || "赛题"}
                      <span className="block font-mono text-xs text-muted-foreground">
                        {shortRev(scenario.revision_id)}
                        {assignedRevisions.has(scenario.revision_id)
                          ? " · 已分配"
                          : ""}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>
          )}
          <Button
            className="self-start"
            disabled={
              pending ||
              groups.pending ||
              !!groups.error ||
              !!existingPair ||
              !redTeam ||
              !blueTeam ||
              revisions.length === 0
            }
            onClick={() => void createPairing()}
          >
            {pending ? "创建中…" : "确认创建"}
          </Button>
        </section>
      )}
      <ResourceState resource={groups}>
        {(groups.data?.matches?.length ?? 0) === 0 ? (
          <Blank
            title="暂无对局"
            description={
              campaign.mode === "adversarial"
                ? "选择红蓝队及赛题后创建对局。"
                : "添加红队后会按比赛赛题顺序生成环境。"
            }
          />
        ) : (
          <div className="divide-y border-y">
            {groups.data?.matches?.map((group: MatchSummary) => {
              const opened = expanded === group.id;
              const ordered = group.environments
                .filter((env) => !isRetired(env))
                .sort((a, b) => a.ordinal - b.ordinal);
              const ready = ordered.filter((env) => {
                const assignment = assignmentByID.get(env.assignment_id);
                return assignment?.active && assignment.phase === "ready";
              }).length;
              return (
                <section key={group.id} className="min-w-0">
                  <button
                    type="button"
                    className="flex w-full min-w-0 flex-wrap items-center gap-x-4 gap-y-1 px-2 py-3 text-left hover:bg-muted/40"
                    aria-expanded={opened}
                    onClick={() => setExpanded(opened ? "" : group.id)}
                  >
                    <ChevronDown
                      className={`size-4 shrink-0 transition-transform ${opened ? "" : "-rotate-90"}`}
                    />
                    <span className="min-w-0 flex-1 font-medium">
                      {matchLabel(campaign, group)}
                    </span>
                    <span className="text-sm text-muted-foreground">
                      {ordered.length} 道题 · {ready} 就绪 · 并行{" "}
                      {group.max_active_environments}
                    </span>
                  </button>
                  {opened && (
                    <div className="min-w-0 border-t bg-muted/10 px-3 py-3 sm:pl-10">
                      {campaign.mode === "adversarial" && editable && (
                        <Button
                          variant="outline"
                          size="sm"
                          className="mb-3"
                          onClick={() => setAddingTo(group.id)}
                        >
                          <Plus data-icon="inline-start" />
                          添加赛题
                        </Button>
                      )}
                      {campaign.mode === "offensive" && (
                        <div className="mb-3 flex flex-wrap items-center gap-2 text-sm">
                          <span className="text-muted-foreground">
                            蓝队观测：
                            {group.blue_team_id
                              ? teamName(group.blue_team_id)
                              : "未分配"}
                          </span>
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => {
                              setObserverGroup(
                                observerGroup === group.id ? "" : group.id,
                              );
                              setObserverTeam(group.blue_team_id ?? "");
                            }}
                          >
                            配置蓝队
                          </Button>
                        </div>
                      )}
                      {observerGroup === group.id &&
                        campaign.mode === "offensive" && (
                          <div className="mb-4 flex max-w-md flex-wrap items-center gap-2">
                            <Select
                              items={teamOptions.filter(
                                (team) => team.value !== group.red_team_id,
                              )}
                              value={observerTeam}
                              onValueChange={(value) =>
                                setObserverTeam(value ?? "")
                              }
                            >
                              <SelectTrigger
                                className="min-w-36 flex-1"
                                disabled={campaign.teams.length < 2}
                              >
                                <SelectValue placeholder="选择蓝队" />
                              </SelectTrigger>
                              <SelectContent>
                                {campaign.teams
                                  .filter(
                                    (team) => team.id !== group.red_team_id,
                                  )
                                  .map((team) => (
                                    <SelectItem key={team.id} value={team.id}>
                                      {team.name || team.id}
                                    </SelectItem>
                                  ))}
                              </SelectContent>
                            </Select>
                            <Button
                              size="sm"
                              disabled={pending || !observerTeam}
                              onClick={() =>
                                void saveObserver(group.id, observerTeam)
                              }
                            >
                              保存
                            </Button>
                            {group.blue_team_id && (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={pending}
                                onClick={() => void saveObserver(group.id, "")}
                              >
                                撤销
                              </Button>
                            )}
                            {campaign.teams.length < 2 && (
                              <span className="w-full text-sm text-muted-foreground">
                                无可选择的蓝队，请先添加另一支队伍
                              </span>
                            )}
                          </div>
                        )}
                      <div className="divide-y border-y">
                        {ordered.map((environment) => (
                          <div
                            key={environment.assignment_id}
                            className="flex min-w-0 flex-wrap items-center gap-3 py-2 text-sm"
                          >
                            <span className="min-w-0 flex-1 break-words">
                              {scenarioName(
                                campaign,
                                environment.scenario_revision_id,
                              )}
                            </span>
                            <span className="text-muted-foreground">
                              {environmentStatus(
                                assignmentByID.get(environment.assignment_id),
                                assignments.pending,
                                assignments.error,
                              )}
                            </span>
                            <LinkButton
                              variant="outline"
                              to={campaignUrl(
                                campaign.id,
                                `environments/${encodeURIComponent(environment.assignment_id)}`,
                              )}
                            >
                              查看环境
                            </LinkButton>
                          </div>
                        ))}
                      </div>
                      {ordered.length === 0 && (
                        <p className="py-2 text-sm text-muted-foreground">
                          暂无环境
                        </p>
                      )}
                      {assignments.error && (
                        <p
                          role="alert"
                          className="mt-2 text-sm text-destructive"
                        >
                          环境状态加载失败
                        </p>
                      )}
                    </div>
                  )}
                </section>
              );
            })}
          </div>
        )}
      </ResourceState>
      {addingMatch && editable && (
        <MatchScenarioAddDialog
          key={`${campaign.id}:${addingMatch.id}`}
          match={addingMatch}
          onClose={() => setAddingTo("")}
          onConflict={groups.refresh}
          onImport={() => {
            refresh();
            groups.refresh();
            assignments.refresh();
            setAddingTo("");
            notify("赛题已添加");
          }}
        />
      )}
    </Page>
  );
}
