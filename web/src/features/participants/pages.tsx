import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "../../components/ui/select";
import { notify } from "../../lib/notify";
import { shortRev } from "../../lib/format";
import { useResource } from "../../hooks/use-resource";
import { useEffect, useState } from "react";
import {
  Copy,
  Eye,
  EyeOff,
  RotateCcw,
  LogOut,
  Plus,
  ChevronDown,
  Upload,
} from "lucide-react";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { adminApi } from "../../lib/api";
import type {
  AddTeamResult,
  ImportTeamsResult,
  AccessCodeResult,
  CampaignMatchList,
  AssignmentList,
  CampaignDetail,
  CampaignMatch,
  MatchGroupList,
} from "../../types";
import {
  Page,
  ResourceState,
  LinkButton,
  Failure,
} from "../../components/page";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "../../components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "../../components/ui/dialog";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldDescription,
} from "../../components/ui/field";
import { Alert, AlertTitle, AlertDescription } from "../../components/ui/alert";
import { Textarea } from "../../components/ui/textarea";
import { Input } from "../../components/ui/input";
import { Button } from "../../components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "../../components/ui/dropdown-menu";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "../../components/ui/tooltip";
import { DataTable, sortableColumn } from "../../components/data-table";
import type { ColumnDef } from "@tanstack/react-table";
import type { CampaignTeam } from "../../types";

export function ParticipantsPage() {
  const { campaign, refresh } = useCampaign();
  const [creating, setCreating] = useState(false);
  const [importing, setImporting] = useState(false);
  const [name, setName] = useState("");
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<Error>();
  const [joinTokens, setJoinTokens] = useState<
    Record<string, { token: string; expires_at: string }>
  >({});
  const [visibleTokens, setVisibleTokens] = useState<Record<string, boolean>>(
    {},
  );
  const [now, setNow] = useState(() => Date.now());
  const teams = campaign.teams;
  const tokenUnavailable =
    campaign.state === "archived" ||
    now >= Date.parse(campaign.window_close_at);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  async function issueToken(teamId: string) {
    try {
      const result = await adminApi.post<{ token: string; expires_at: string }>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(teamId)}/join-token`,
      );
      setJoinTokens((current) => ({ ...current, [teamId]: result }));
      setVisibleTokens((current) => ({ ...current, [teamId]: true }));
      notify("队伍 token 已生成");
    } catch (e) {
      notify(e instanceof Error ? e.message : String(e), "error");
    }
  }

  return (
    <Page
      title="队伍"
      description="管理本场比赛的参赛队伍与加入凭据。"
      actions={
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button />}>
            <Plus data-icon="inline-start" />
            添加队伍
            <ChevronDown data-icon="inline-end" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-40">
            <DropdownMenuGroup>
              <DropdownMenuItem onClick={() => setCreating(true)}>
                <Plus />
                新建队伍
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setImporting(true)}>
                <Upload />
                批量导入
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      }
    >
      <AccessPanel />
      <DataTable<CampaignTeam, unknown>
        data={teams}
        columns={
          [
            {
              accessorKey: "name",
              header: sortableColumn<CampaignTeam>("队伍"),
              cell: ({ row }) => (
                <div>
                  <span className="font-medium">
                    {row.original.name || row.original.id}
                  </span>
                  {row.original.name && (
                    <p className="font-mono text-xs text-muted-foreground">
                      {row.original.id}
                    </p>
                  )}
                </div>
              ),
            },
            {
              id: "actions",
              header: "加入凭据",
              cell: ({ row }) => {
                const team = row.original;
                const token = joinTokens[team.id];
                return token ? (
                  <div className="flex items-center gap-1">
                    <span className="w-28 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">
                      {visibleTokens[team.id] ? token.token : "••••••••••••"}
                    </span>
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label="复制队伍 token"
                      title="复制队伍 token"
                      onClick={async () => {
                        try {
                          await navigator.clipboard.writeText(token.token);
                          notify("队伍 token 已复制");
                        } catch {
                          notify("复制失败，请手动复制", "error");
                        }
                      }}
                    >
                      <Copy />
                    </Button>
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={
                        visibleTokens[team.id]
                          ? "隐藏队伍 token"
                          : "显示队伍 token"
                      }
                      title={
                        visibleTokens[team.id]
                          ? "隐藏队伍 token"
                          : "显示队伍 token"
                      }
                      onClick={() =>
                        setVisibleTokens((current) => ({
                          ...current,
                          [team.id]: !current[team.id],
                        }))
                      }
                    >
                      {visibleTokens[team.id] ? <EyeOff /> : <Eye />}
                    </Button>
                    <Tooltip>
                      <TooltipTrigger render={<span className="inline-flex" />}>
                        <Button
                          size="icon"
                          variant="ghost"
                          disabled={tokenUnavailable}
                          aria-label="重新生成队伍 token"
                          title={
                            tokenUnavailable
                              ? "比赛已结束，无法重新生成 token"
                              : "重新生成队伍 token"
                          }
                          onClick={() => issueToken(team.id)}
                        >
                          <RotateCcw />
                        </Button>
                      </TooltipTrigger>
                      <TooltipContent>
                        {tokenUnavailable
                          ? "比赛已结束，无法重新生成 token"
                          : "重新生成队伍 token"}
                      </TooltipContent>
                    </Tooltip>
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label="撤销队伍登录 session"
                      title="撤销队伍登录 session"
                      onClick={async () => {
                        try {
                          await adminApi.post(
                            `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(team.id)}/sessions/revoke`,
                          );
                          notify("队伍登录 session 已撤销");
                        } catch (e) {
                          notify(
                            e instanceof Error ? e.message : String(e),
                            "error",
                          );
                        }
                      }}
                    >
                      <LogOut />
                    </Button>
                  </div>
                ) : (
                  <Tooltip>
                    <TooltipTrigger render={<span className="inline-flex" />}>
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={tokenUnavailable}
                        title={
                          tokenUnavailable
                            ? "比赛已结束，无法生成 token"
                            : "生成队伍 token"
                        }
                        onClick={() => issueToken(team.id)}
                      >
                        生成 token
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent>
                      {tokenUnavailable
                        ? "比赛已结束，无法生成 token"
                        : "生成队伍 token"}
                    </TooltipContent>
                  </Tooltip>
                );
              },
            },
          ] as ColumnDef<CampaignTeam, unknown>[]
        }
        filters={[{ id: "name", label: "队伍", placeholder: "筛选队伍名称" }]}
        emptyTitle="没有匹配的参赛队伍"
        emptyDescription="导入名单或新建队伍后，即可在这里发放登录凭证。"
      />
      <Dialog open={creating} onOpenChange={(v) => !pending && setCreating(v)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>新建队伍</DialogTitle>
            <DialogDescription>
              创建后会返回该队伍的可复用登录凭证；原文只在当前响应中显示。
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
            onSubmit={async (e) => {
              e.preventDefault();
              setPending("create");
              setError(undefined);
              try {
                const r = await adminApi.post<AddTeamResult>(
                  `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams`,
                  { name: name.trim() || undefined },
                );
                const teamToken = r.team_token;
                const expiresAt = r.expires_at;
                if (teamToken && expiresAt) {
                  setJoinTokens((current) => ({
                    ...current,
                    [r.team_id]: { token: teamToken, expires_at: expiresAt },
                  }));
                  setVisibleTokens((current) => ({
                    ...current,
                    [r.team_id]: true,
                  }));
                }
                setCreating(false);
                setName("");
                refresh();
                notify("队伍已创建");
              } catch (e) {
                setError(e as Error);
              } finally {
                setPending(undefined);
              }
            }}
          >
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="team-name">队伍名称</FieldLabel>
                <Input
                  id="team-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
                <FieldDescription>可留空，由系统分配标识。</FieldDescription>
              </Field>
            </FieldGroup>
            {error && <Failure error={error} />}
            <Button type="submit" disabled={!!pending}>
              {pending ? "创建中…" : "创建队伍"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>
      <ImportDialog open={importing} onOpenChange={setImporting} />
    </Page>
  );
}
function previewRows(csv: string) {
  return csv
    .replace(/^\uFEFF/, "")
    .split(/\r?\n/)
    .filter((s) => s.trim())
    .map((line, i) => {
      const cells = line.split(",").map((s) => s.trim());
      return {
        line: i + 1,
        id: cells[0],
        name: cells[1] || "",
        error:
          cells.length > 2
            ? "每行最多包含学号和姓名"
            : !cells[0]
              ? "缺少学号"
              : "",
      };
    });
}
function ImportDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { campaign, refresh } = useCampaign();
  const [csv, setCsv] = useState("");
  const [step, setStep] = useState<"input" | "preview" | "result">("input");
  const [result, setResult] = useState<ImportTeamsResult>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const rows = previewRows(csv);
  function changeOpen(next: boolean) {
    if (pending) return;
    onOpenChange(next);
    if (!next) {
      setCsv("");
      setStep("input");
      setResult(undefined);
      setError(undefined);
    }
  }
  async function submit() {
    setPending(true);
    setError(undefined);
    try {
      const r = await adminApi.post<ImportTeamsResult>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/import`,
        { csv },
      );
      setResult(r);
      setStep("result");
      refresh();
    } catch (e) {
      setError(e as Error);
    } finally {
      setPending(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>批量导入队伍</DialogTitle>
          <DialogDescription>
            {step === "input"
              ? "粘贴名单或上传 CSV / TXT 文件；每行一个学号或“学号,姓名”，建立一支队伍。"
              : step === "preview"
                ? `检查 ${rows.length} 行名单后确认导入。最终结果以服务端返回为准。`
                : "请检查导入结果和新生成的登录凭据。"}
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-h-0 flex-col gap-4">
          {error && <Failure error={error} />}
          {step === "input" && (
            <>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="csv-text">队伍名单</FieldLabel>
                  <Textarea
                    id="csv-text"
                    value={csv}
                    onChange={(e) => setCsv(e.target.value)}
                    placeholder={"2000010001\n2000010002,张三"}
                    className="min-h-40"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="csv-file">上传文件</FieldLabel>
                  <Input
                    id="csv-file"
                    type="file"
                    accept=".csv,.txt"
                    onChange={async (e) => {
                      const file = e.target.files?.[0];
                      if (file) {
                        try {
                          setCsv(await file.text());
                          setError(undefined);
                        } catch (e) {
                          setError(e as Error);
                        }
                      }
                    }}
                  />
                </Field>
              </FieldGroup>
              <DialogFooter>
                <Button variant="outline" onClick={() => changeOpen(false)}>
                  取消导入
                </Button>
                <Button
                  disabled={!csv.trim()}
                  onClick={() => setStep("preview")}
                >
                  预览导入
                </Button>
              </DialogFooter>
            </>
          )}
          {step === "preview" && (
            <>
              <div className="max-h-80 overflow-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>行</TableHead>
                      <TableHead>学号</TableHead>
                      <TableHead>姓名</TableHead>
                      <TableHead>格式</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {rows.map((r) => (
                      <TableRow key={r.line}>
                        <TableCell>{r.line}</TableCell>
                        <TableCell>{r.id}</TableCell>
                        <TableCell>{r.name || "未填写"}</TableCell>
                        <TableCell>{r.error || "通过"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
              <DialogFooter>
                <Button
                  variant="outline"
                  disabled={pending}
                  onClick={() => changeOpen(false)}
                >
                  取消导入
                </Button>
                <Button
                  disabled={pending}
                  variant="outline"
                  onClick={() => setStep("input")}
                >
                  返回修改
                </Button>
                <Button
                  disabled={
                    pending || !rows.length || rows.some((r) => !!r.error)
                  }
                  onClick={submit}
                >
                  {pending ? "导入中…" : "确认导入"}
                </Button>
              </DialogFooter>
            </>
          )}
          {step === "result" && result && (
            <>
              <Alert>
                <AlertTitle>
                  已导入 {result.imported} / {result.total} 支队伍
                </AlertTitle>
                <AlertDescription>
                  {result.failures?.length
                    ? "部分内容未导入，请根据下方原因修正失败条目。成功条目无需再次提交。"
                    : "名单已导入，可以返回队伍页面发放登录凭证。"}
                </AlertDescription>
              </Alert>
              {result.failures?.map((failure, i) => (
                <p key={i} className="break-words text-sm text-destructive">
                  {failure}
                </p>
              ))}
              {result.team_tokens &&
                Object.keys(result.team_tokens).length > 0 && (
                  <div className="flex flex-col gap-2 rounded-md border p-3">
                    <p className="text-sm font-medium">
                      新生成的队伍登录 token
                    </p>
                    {Object.entries(result.team_tokens).map(
                      ([teamId, token]) => (
                        <div
                          key={teamId}
                          className="flex items-center gap-2 text-sm"
                        >
                          <span className="w-24 shrink-0 truncate font-mono text-xs">
                            {teamId}
                          </span>
                          <Input
                            readOnly
                            value={token}
                            aria-label={`${teamId} 的队伍 token`}
                            className="min-w-0 flex-1"
                          />
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={`复制 ${teamId} 的队伍 token`}
                            onClick={() => navigator.clipboard.writeText(token)}
                          >
                            <Copy />
                          </Button>
                        </div>
                      ),
                    )}
                  </div>
                )}
              <DialogFooter>
                {result.failures?.length ? (
                  <Button variant="outline" onClick={() => setStep("input")}>
                    返回修改
                  </Button>
                ) : null}
                <Button onClick={() => changeOpen(false)}>完成</Button>
              </DialogFooter>
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
function AccessPanel() {
  const { campaign } = useCampaign();
  const codeResource = useResource(`access-code:${campaign.id}`, () =>
    adminApi.get<AccessCodeResult>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/access-code`,
    ),
  );
  const code = codeResource.data?.access_code;
  const url = `${window.location.origin}/?campaign=${encodeURIComponent(campaign.id)}`;
  const [confirming, setConfirming] = useState(false);
  const [saving, setSaving] = useState(false);
  async function copyAccess() {
    if (!code) return;
    try {
      await navigator.clipboard.writeText(`参赛链接：${url}\n比赛码：${code}`);
      notify("准入信息已复制");
    } catch {
      notify("复制失败，请手动选择内容复制", "error");
    }
  }
  async function saveCode() {
    setSaving(true);
    try {
      await adminApi.post(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/access-code${codeResource.data?.configured ? "/reset" : ""}`,
      );
      codeResource.refresh();
      setConfirming(false);
      notify(codeResource.data?.configured ? "比赛码已重置" : "比赛码已生成");
    } catch (e) {
      notify(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setSaving(false);
    }
  }
  return (
    <section
      aria-label="参赛准入"
      className="flex min-w-0 flex-col gap-3 border-b pb-4"
    >
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-sm font-medium">参赛准入</h2>
        <div className="flex items-center gap-1">
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={!code}
            aria-label="复制准入信息"
            title="复制准入信息"
            onClick={copyAccess}
          >
            <Copy />
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={saving || !codeResource.data}
            aria-label={
              codeResource.data?.configured ? "重置比赛码" : "生成比赛码"
            }
            title={codeResource.data?.configured ? "重置比赛码" : "生成比赛码"}
            onClick={() => setConfirming(true)}
          >
            <RotateCcw />
          </Button>
        </div>
      </div>
      <div className="grid min-w-0 gap-3 sm:grid-cols-2">
        <div className="min-w-0">
          <FieldLabel
            htmlFor="campaign-entry-url"
            className="mb-1 text-xs text-muted-foreground"
          >
            参赛链接
          </FieldLabel>
          <Input
            id="campaign-entry-url"
            readOnly
            value={url}
            className="min-w-0 font-mono text-xs"
          />
        </div>
        <div className="min-w-0">
          <FieldLabel
            htmlFor="campaign-entry-code"
            className="mb-1 text-xs text-muted-foreground"
          >
            比赛码
          </FieldLabel>
          <ResourceState resource={codeResource}>
            <Input
              id="campaign-entry-code"
              readOnly
              value={code ?? ""}
              placeholder="尚未生成比赛码"
              className="min-w-0 font-mono text-xs"
            />
          </ResourceState>
        </div>
      </div>
      <Dialog
        open={confirming}
        onOpenChange={(open) => !saving && setConfirming(open)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {codeResource.data?.configured ? "重置比赛码？" : "生成比赛码？"}
            </DialogTitle>
            <DialogDescription>
              新比赛码将持续显示。重置后旧码失效，已加入的队伍不受影响。
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={saving}
              onClick={() => setConfirming(false)}
            >
              取消
            </Button>
            <Button disabled={saving} onClick={saveCode}>
              {saving ? "保存中…" : "确认"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}

export function MatchesPage() {
  const { campaign } = useCampaign();
  const [showCreate, setShowCreate] = useState(false);
  const [redTeam, setRedTeam] = useState("");
  const [blueTeam, setBlueTeam] = useState("");
  const [revision, setRevision] = useState("");
  const [pending, setPending] = useState(false);
  const matches = useResource(
    `matches:${campaign.id}`,
    () =>
      adminApi.get<CampaignMatchList>(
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
  const matchGroups = useResource(
    `match-groups:${campaign.id}`,
    () =>
      adminApi.get<MatchGroupList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/match-groups`,
      ),
    15000,
  );

  async function createMatch() {
    setPending(true);
    try {
      await adminApi.post(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
        {
          revision_id: revision,
          red_team_id: redTeam,
          blue_team_id: blueTeam || undefined,
        },
      );
      notify("对局已创建");
      matches.refresh();
      assignments.refresh();
      setRedTeam("");
      setBlueTeam("");
      setRevision("");
      setShowCreate(false);
    } catch (error) {
      notify(error instanceof Error ? error.message : String(error), "error");
    } finally {
      setPending(false);
    }
  }

  return (
    <Page
      title="对局"
      description="配置红蓝席位并查看每个赛题环境。"
      actions={
        <Button onClick={() => setShowCreate((current) => !current)}>
          {showCreate ? "取消创建" : "新建对局"}
        </Button>
      }
    >
      <MatchPanel
        campaign={campaign}
        matchGroups={matchGroups.data?.match_groups ?? []}
        matches={matches.data?.matches ?? []}
        matchResource={matches}
        assignments={assignments.data?.assignments ?? []}
        assignmentResource={assignments}
        redTeam={redTeam}
        blueTeam={blueTeam}
        revision={revision}
        onRed={(value) => {
          setRedTeam(value);
          if (value === blueTeam) setBlueTeam("");
        }}
        onBlue={setBlueTeam}
        onRevision={setRevision}
        pending={pending}
        showCreate={showCreate}
        onCreate={createMatch}
      />
    </Page>
  );
}

function MatchPanel({
  campaign,
  matchGroups,
  matches,
  matchResource,
  assignments,
  assignmentResource,
  redTeam,
  blueTeam,
  revision,
  onRed,
  onBlue,
  onRevision,
  pending,
  showCreate,
  onCreate,
}: {
  campaign: CampaignDetail;
  matchGroups: MatchGroupList["match_groups"];
  matches: CampaignMatch[];
  matchResource: {
    data?: CampaignMatchList;
    error?: Error;
    pending: boolean;
    refresh: () => void;
  };
  assignments: AssignmentList["assignments"];
  assignmentResource: {
    data?: AssignmentList;
    error?: Error;
    pending: boolean;
    refresh: () => void;
  };
  redTeam: string;
  blueTeam: string;
  revision: string;
  onRed: (v: string) => void;
  onBlue: (v: string) => void;
  onRevision: (v: string) => void;
  pending: boolean;
  showCreate: boolean;
  onCreate: () => Promise<void>;
}) {
  const availableBlueTeams = campaign.teams.filter((t) => t.id !== redTeam);
  return (
    <div className="flex flex-col gap-4">
      {matchGroups.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>Match 总览</CardTitle>
            <CardDescription>
              一个 Match
              聚合该红队在本场比赛中的多道题目环境；具体启动、停止和重置仍在环境页操作。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-2">
            {matchGroups.map((group) => (
              <div
                key={group.id}
                className="flex flex-wrap items-center justify-between gap-3 rounded-md border px-3 py-2 text-sm"
              >
                <div className="min-w-0">
                  <p className="font-medium">
                    {campaign.teams.find(
                      (team) => team.id === group.red_team_id,
                    )?.name ?? group.red_team_id}
                  </p>
                  <p
                    className="truncate font-mono text-xs text-muted-foreground"
                    title={group.id}
                  >
                    {group.id}
                  </p>
                </div>
                <span className="text-muted-foreground">
                  {group.environments.length} 道题 · 并行上限{" "}
                  {group.max_active_environments}
                </span>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      <Card>
        <CardHeader>
          <CardTitle>对局列表</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {showCreate && (
            <div className="flex flex-col gap-3 rounded-md border bg-muted/30 p-3">
              <p className="text-sm text-muted-foreground">
                {campaign.mode === "adversarial"
                  ? "对抗模式必须选择蓝队。"
                  : "蓝队可选，加入后只能读取观测。"}
              </p>
              <div className="grid min-w-0 grid-cols-1 gap-3 md:grid-cols-3">
                <Select
                  value={revision}
                  onValueChange={(v) => onRevision(v ?? "")}
                >
                  <SelectTrigger className="w-full min-w-0" title={revision}>
                    <SelectValue className="min-w-0 truncate">
                      {(value: string | null) => {
                        if (!value) return "选择赛题";
                        const scenario = campaign.scenarios.find(
                          (item) => item.revision_id === value,
                        );
                        return `${scenario?.display_name || "赛题"} · ${shortRev(value)}`;
                      }}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {campaign.scenarios.map((s) => (
                      <SelectItem
                        key={s.revision_id}
                        value={s.revision_id}
                        title={s.revision_id}
                      >
                        <span className="min-w-0 truncate">
                          {s.display_name || "赛题"}
                        </span>
                        <span className="shrink-0 font-mono text-xs text-muted-foreground">
                          {shortRev(s.revision_id)}
                        </span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Select value={redTeam} onValueChange={(v) => onRed(v ?? "")}>
                  <SelectTrigger className="w-full min-w-0">
                    <SelectValue
                      className="min-w-0 truncate"
                      placeholder="选择红队"
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {campaign.teams.map((t) => (
                      <SelectItem key={t.id} value={t.id}>
                        {t.name || t.id}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Select value={blueTeam} onValueChange={(v) => onBlue(v ?? "")}>
                  <SelectTrigger
                    className="w-full min-w-0"
                    disabled={availableBlueTeams.length === 0}
                  >
                    <SelectValue
                      className="min-w-0 truncate"
                      placeholder={
                        campaign.mode === "adversarial"
                          ? "选择蓝队（必选）"
                          : "选择蓝队（可选）"
                      }
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {availableBlueTeams.map((t) => (
                      <SelectItem key={t.id} value={t.id}>
                        {t.name || t.id}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {availableBlueTeams.length === 0 && (
                <p className="text-sm text-muted-foreground">
                  {campaign.mode === "offensive"
                    ? "无可选择的蓝队，可留空"
                    : "无可选择的蓝队，请先添加另一支队伍"}
                </p>
              )}
              <Button
                disabled={
                  pending ||
                  !revision ||
                  !redTeam ||
                  (campaign.mode === "adversarial" && !blueTeam)
                }
                onClick={onCreate}
              >
                {pending ? "创建中…" : "确认创建"}
              </Button>
            </div>
          )}
          <ResourceState resource={matchResource}>
            <ResourceState resource={assignmentResource}>
              <DataTable<CampaignMatch, unknown>
                data={matches}
                emptyTitle="暂无对局"
                emptyDescription="点击新建对局，为赛题安排红队和可选蓝队。"
                columns={[
                  {
                    id: "scenario",
                    header: "赛题",
                    cell: ({ row }) => {
                      const revision = assignments.find(
                        (assignment) =>
                          assignment.assignment_id ===
                          row.original.assignment_id,
                      )?.scenario_revision_id;
                      return (
                        campaign.scenarios.find(
                          (scenario) => scenario.revision_id === revision,
                        )?.display_name ??
                        revision ??
                        "未知赛题"
                      );
                    },
                  },
                  {
                    id: "red",
                    header: "红队席位",
                    cell: ({ row }) => {
                      const id = row.original.seats.find(
                        (seat) => seat.role === "red",
                      )?.team_id;
                      return (
                        campaign.teams.find((team) => team.id === id)?.name ??
                        id ??
                        "未配置"
                      );
                    },
                  },
                  {
                    id: "blue",
                    header: "蓝队席位",
                    cell: ({ row }) => {
                      const id = row.original.seats.find(
                        (seat) => seat.role === "blue",
                      )?.team_id;
                      return id
                        ? (campaign.teams.find((team) => team.id === id)
                            ?.name ?? id)
                        : "未配置";
                    },
                  },
                  {
                    id: "state",
                    header: "状态",
                    cell: ({ row }) => {
                      const phase = assignments.find(
                        (assignment) =>
                          assignment.assignment_id ===
                          row.original.assignment_id,
                      )?.phase;
                      return phase === "ready"
                        ? "就绪"
                        : phase === "failed"
                          ? "失败"
                          : phase === "gone"
                            ? "未启动"
                            : "准备中";
                    },
                  },
                  {
                    id: "environment",
                    header: "环境",
                    cell: ({ row }) => (
                      <LinkButton
                        variant="outline"
                        to={campaignUrl(
                          campaign.id,
                          `environments/${encodeURIComponent(row.original.assignment_id)}`,
                        )}
                      >
                        查看
                      </LinkButton>
                    ),
                  },
                ]}
              />
            </ResourceState>
          </ResourceState>
        </CardContent>
      </Card>
    </div>
  );
}
