import { ActionConfirmation } from "../../components/action-confirmation";
import { enrollmentBlockReason } from "./enrollment";
import { notify } from "../../lib/notify";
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
import { useCampaign } from "../campaigns/context";
import { ImportDialog } from "./import-dialog";
import { adminApi } from "../../lib/api";
import type { AddTeamResult, AccessCodeResult } from "../../types";
import { Page, ResourceState, Failure } from "../../components/page";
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
  const [confirming, setConfirming] = useState<{
    team: CampaignTeam;
    kind: "token" | "sessions";
  }>();
  const enrollmentReason = enrollmentBlockReason(campaign, now);
  const teams = campaign.teams;
  const tokenUnavailable =
    campaign.state === "archived" ||
    now >= Date.parse(campaign.window_close_at);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  async function issueToken(teamId: string) {
    if (tokenUnavailable || Date.now() >= Date.parse(campaign.window_close_at))
      throw new Error("比赛已结束，无法生成 token");
    const result = await adminApi.post<{ token: string; expires_at: string }>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(teamId)}/join-token`,
    );
    setJoinTokens((current) => ({ ...current, [teamId]: result }));
    setVisibleTokens((current) => ({ ...current, [teamId]: true }));
    notify("队伍 token 已生成");
  }

  return (
    <Page
      title="队伍"
      description="管理本场比赛的参赛队伍与加入凭据。"
      actions={
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button disabled={!!enrollmentReason} title={enrollmentReason} />
            }
          >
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
      {enrollmentReason && (
        <p role="status" className="text-sm text-muted-foreground">
          {enrollmentReason}
        </p>
      )}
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
                return (
                  <div className="flex flex-wrap items-center gap-1">
                    {token ? (
                      <div className="flex items-center gap-1">
                        <span className="w-28 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">
                          {visibleTokens[team.id]
                            ? token.token
                            : "••••••••••••"}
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
                          <TooltipTrigger
                            render={<span className="inline-flex" />}
                          >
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
                              onClick={() =>
                                setConfirming({ team, kind: "token" })
                              }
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
                      </div>
                    ) : (
                      <Tooltip>
                        <TooltipTrigger
                          render={<span className="inline-flex" />}
                        >
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={tokenUnavailable}
                            title={
                              tokenUnavailable
                                ? "比赛已结束，无法生成 token"
                                : "生成队伍 token"
                            }
                            onClick={() =>
                              setConfirming({ team, kind: "token" })
                            }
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
                    )}
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label="撤销队伍登录 session"
                      title="撤销队伍登录 session"
                      onClick={() => setConfirming({ team, kind: "sessions" })}
                    >
                      <LogOut />
                    </Button>
                  </div>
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
              const reason = enrollmentBlockReason(campaign, Date.now());
              if (reason) {
                setError(new Error(reason));
                return;
              }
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
            {enrollmentReason && <p role="status">{enrollmentReason}</p>}
            {error && <Failure error={error} />}
            <Button type="submit" disabled={!!pending || !!enrollmentReason}>
              {pending ? "创建中…" : "创建队伍"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>
      <ImportDialog
        open={importing}
        onOpenChange={setImporting}
        blockedReason={enrollmentReason}
      />
      {confirming && (
        <ActionConfirmation
          key={`${confirming.team.id}:${confirming.kind}`}
          title={`${confirming.kind === "token" ? "重新生成登录凭据" : "撤销全部队伍登录会话"}：${confirming.team.name || confirming.team.id}？`}
          description={
            confirming.kind === "token"
              ? "该队伍之前的 token 将立即失效，新 token 原文仅在本页展示。已有登录会话仍有效；如需退出会话，请另行撤销。"
              : "该队伍通过 team token 建立的全部登录会话将失效。持有有效 token 的用户仍可再次登录；此操作不暂停平台账号。"
          }
          disabled={confirming.kind === "token" && tokenUnavailable}
          onClose={() => setConfirming(undefined)}
          action={async () => {
            if (confirming.kind === "token")
              await issueToken(confirming.team.id);
            else {
              await adminApi.post(
                `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(confirming.team.id)}/sessions/revoke`,
              );
              notify("队伍登录 session 已撤销");
            }
            refresh();
          }}
        />
      )}
    </Page>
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
      notify(e instanceof Error ? e : new Error(String(e)), "error");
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
