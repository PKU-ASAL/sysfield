import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "../../components/ui/select";
import { notify } from "../../lib/notify";
import { useResource } from "../../hooks/use-resource";
import { useEffect, useState } from "react";
import { Copy, Eye, EyeOff, RotateCcw, LogOut } from "lucide-react";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { adminApi } from "../../lib/api";
import type {
  AddTeamResult,
  ImportTeamsResult,
  AccessCodeResult,
  CampaignMatchList,
  CampaignDetail,
  CampaignMatch,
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
  CardContent,
  CardDescription,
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
  const matches = useResource(
    `matches:${campaign.id}`,
    () =>
      adminApi.get<CampaignMatchList>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/matches`,
      ),
    15000,
  );
  const [redTeam, setRedTeam] = useState("");
  const [blueTeam, setBlueTeam] = useState("");
  const [revision, setRevision] = useState("");
  const [creatingMatch, setCreatingMatch] = useState(false);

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
      description="管理本场比赛的参赛队伍、准入信息与加入凭据。"
      actions={
        <>
          <LinkButton
            to={campaignUrl(campaign.id, "participants/import")}
            variant="outline"
          >
            批量导入
          </LinkButton>
          <Button onClick={() => setCreating(true)}>新建队伍</Button>
        </>
      }
    >
      <AccessPage />
      <MatchPanel
        campaign={campaign}
        matches={matches.data?.matches ?? []}
        matchResource={matches}
        redTeam={redTeam}
        blueTeam={blueTeam}
        revision={revision}
        onRed={setRedTeam}
        onBlue={setBlueTeam}
        onRevision={setRevision}
        pending={creatingMatch}
        onCreate={async () => {
          setCreatingMatch(true);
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
            setRedTeam("");
            setBlueTeam("");
            setRevision("");
          } catch (e) {
            notify(e instanceof Error ? e.message : String(e), "error");
          } finally {
            setCreatingMatch(false);
          }
        }}
      />
      <DataTable<CampaignTeam, unknown>
        data={teams}
        columns={
          [
            {
              accessorKey: "name",
              header: sortableColumn<CampaignTeam>("队伍"),
              cell: ({ row }) => (
                <span className="font-medium">
                  {row.original.name || row.original.id}
                </span>
              ),
            },
            {
              accessorKey: "id",
              header: sortableColumn<CampaignTeam>("标识"),
              cell: ({ row }) => (
                <span className="font-mono text-xs text-muted-foreground">
                  {row.original.id}
                </span>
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
        filters={[
          { id: "name", label: "队伍", placeholder: "筛选队伍名称" },
          { id: "id", label: "标识", placeholder: "筛选队伍标识" },
        ]}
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
export function ImportPage() {
  const { campaign, refresh } = useCampaign();
  const [csv, setCsv] = useState("");
  const [step, setStep] = useState<"input" | "preview" | "result">("input");
  const [result, setResult] = useState<ImportTeamsResult>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const rows = previewRows(csv);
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
    <Page
      title="导入参加者"
      description="每行一个学号，或“学号,姓名”。每个学号将建立一支队伍，重复与容量限制由服务端检查。"
      actions={
        <LinkButton
          to={campaignUrl(campaign.id, "participants")}
          variant="outline"
        >
          返回队伍
        </LinkButton>
      }
    >
      <div className="max-w-3xl">
        <ol
          aria-label="导入步骤"
          className="mb-6 flex gap-6 text-sm text-muted-foreground"
        >
          {[
            ["input", "1. 输入名单"],
            ["preview", "2. 检查内容"],
            ["result", "3. 导入结果"],
          ].map(([value, label]) => (
            <li
              aria-current={step === value ? "step" : undefined}
              className={step === value ? "font-medium text-foreground" : ""}
              key={value}
            >
              {label}
            </li>
          ))}
        </ol>
        <Card>
          <CardHeader>
            <CardTitle>
              {step === "input"
                ? "名单内容"
                : step === "preview"
                  ? "确认导入内容"
                  : "导入结果"}
            </CardTitle>
            <CardDescription>
              {step === "preview"
                ? `共 ${rows.length} 行；预览只检查基础格式，最终结果以服务端返回为准。`
                : "支持直接粘贴或上传 UTF-8 CSV / TXT 文件。"}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            {error && <Failure error={error} />}{" "}
            {step === "input" && (
              <>
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="csv-text">参加者名单</FieldLabel>
                    <Textarea
                      id="csv-text"
                      value={csv}
                      onChange={(e) => setCsv(e.target.value)}
                      placeholder={"2000010001\n2000010002,张三"}
                      className="min-h-60"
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
                <Button
                  className="self-end"
                  disabled={!csv.trim()}
                  onClick={() => setStep("preview")}
                >
                  预览导入
                </Button>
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
                <div className="flex justify-between gap-3">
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
                </div>
              </>
            )}
            {step === "result" && result && (
              <>
                <Alert>
                  <AlertTitle>
                    已导入 {result.imported} / {result.total} 名参加者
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
                            <span className="w-28 shrink-0 font-mono text-xs">
                              {teamId}
                            </span>
                            <Input
                              readOnly
                              value={token}
                              aria-label={`${teamId} 的队伍 token`}
                            />
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              aria-label={`复制 ${teamId} 的队伍 token`}
                              onClick={() =>
                                navigator.clipboard.writeText(token)
                              }
                            >
                              <Copy />
                            </Button>
                          </div>
                        ),
                      )}
                    </div>
                  )}
                <div className="flex flex-wrap gap-3">
                  <Button variant="outline" onClick={() => setStep("input")}>
                    返回修改
                  </Button>
                  <LinkButton to={campaignUrl(campaign.id, "participants")}>
                    查看参赛队伍
                  </LinkButton>
                </div>
              </>
            )}
          </CardContent>
        </Card>
      </div>
    </Page>
  );
}
export function AccessPage() {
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
  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      notify("已复制");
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
    <Card>
      <CardHeader>
        <CardTitle>准入信息</CardTitle>
        <CardDescription>
          分享参赛链接与比赛码；队伍专属 token 在下方管理。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <FieldLabel htmlFor="campaign-entry-url" className="w-16 shrink-0">
            参赛链接
          </FieldLabel>
          <Input
            id="campaign-entry-url"
            readOnly
            value={url}
            className="min-w-0 flex-1 font-mono"
          />
          <Button
            size="icon"
            variant="ghost"
            aria-label="复制参赛链接"
            title="复制参赛链接"
            onClick={() => copy(url)}
          >
            <Copy />
          </Button>
          <span className="size-8 shrink-0" aria-hidden="true" />
        </div>
        <ResourceState resource={codeResource}>
          <div className="flex min-w-0 items-center gap-2">
            <FieldLabel htmlFor="campaign-entry-code" className="w-16 shrink-0">
              比赛码
            </FieldLabel>
            <Input
              id="campaign-entry-code"
              readOnly
              value={code ?? ""}
              placeholder="尚未生成比赛码"
              className="min-w-0 flex-1 font-mono"
            />
            <Button
              size="icon"
              variant="ghost"
              disabled={!code}
              aria-label="复制比赛码"
              title="复制比赛码"
              onClick={() => code && copy(code)}
            >
              <Copy />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              disabled={saving}
              aria-label={
                codeResource.data?.configured ? "重置比赛码" : "生成比赛码"
              }
              title={
                codeResource.data?.configured ? "重置比赛码" : "生成比赛码"
              }
              onClick={() => setConfirming(true)}
            >
              <RotateCcw />
            </Button>
          </div>
        </ResourceState>
      </CardContent>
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
    </Card>
  );
}

function MatchPanel({
  campaign,
  matches,
  matchResource,
  redTeam,
  blueTeam,
  revision,
  onRed,
  onBlue,
  onRevision,
  pending,
  onCreate,
}: {
  campaign: CampaignDetail;
  matches: CampaignMatch[];
  matchResource: {
    data?: CampaignMatchList;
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
  onCreate: () => Promise<void>;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>红蓝对局</CardTitle>
        <CardDescription>
          {campaign.mode === "adversarial"
            ? "adversarial：必须配对一支红队和一支蓝队，共享一个题目环境。"
            : "offensive：可选蓝队，只读观测。"}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Select value={revision} onValueChange={(v) => onRevision(v ?? "")}>
            <SelectTrigger>
              <SelectValue placeholder="选择赛题" />
            </SelectTrigger>
            <SelectContent>
              {campaign.scenarios.map((s) => (
                <SelectItem key={s.revision_id} value={s.revision_id}>
                  {s.display_name || s.revision_id}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={redTeam} onValueChange={(v) => onRed(v ?? "")}>
            <SelectTrigger>
              <SelectValue placeholder="选择红队" />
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
            <SelectTrigger>
              <SelectValue
                placeholder={
                  campaign.mode === "adversarial"
                    ? "选择蓝队（必选）"
                    : "选择蓝队（可选）"
                }
              />
            </SelectTrigger>
            <SelectContent>
              {campaign.teams
                .filter((t) => t.id !== redTeam)
                .map((t) => (
                  <SelectItem key={t.id} value={t.id}>
                    {t.name || t.id}
                  </SelectItem>
                ))}
            </SelectContent>
          </Select>
        </div>
        <Button
          disabled={
            pending ||
            !revision ||
            !redTeam ||
            (campaign.mode === "adversarial" && !blueTeam)
          }
          onClick={onCreate}
        >
          {pending ? "创建中…" : "创建对局"}
        </Button>
        <ResourceState resource={matchResource}>
          <DataTable<CampaignMatch, unknown>
            data={matches}
            emptyTitle="暂无对局"
            emptyDescription="选择赛题和红队创建 finalized Match；offensive 模式可添加只读蓝队。"
            columns={[
              {
                accessorKey: "id",
                header: "Match",
                cell: ({ row }) => (
                  <div>
                    <span className="font-mono text-xs">{row.original.id}</span>
                    <p className="font-mono text-xs text-muted-foreground">
                      {row.original.assignment_id}
                    </p>
                  </div>
                ),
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
                    ? (campaign.teams.find((team) => team.id === id)?.name ??
                        id)
                    : "未配置";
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
      </CardContent>
    </Card>
  );
}
