import { ActionConfirmation } from "../../components/action-confirmation";
import { enrollmentBlockReason } from "./enrollment";
import { notify } from "../../lib/notify";
import { useResource } from "../../hooks/use-resource";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  Copy,
  Eye,
  EyeOff,
  RotateCcw,
  LogOut,
  Plus,
  ChevronDown,
  Upload,
  Download,
} from "lucide-react";
import { useCampaign } from "../campaigns/context";
import { ImportDialog } from "./import-dialog";
import { adminApi } from "../../lib/api";
import {
  activeInvitation,
  invitationCSV,
  downloadInvitations,
  type TeamInvitation,
} from "./invitation-export";
import type { ImportTeamsResult } from "../../types";
import type { AddTeamResult, AccessCodeResult } from "../../types";
import { Page, ResourceState, Failure } from "../../components/page";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { DataTable, sortableColumn } from "../../components/data-table";
import type { ColumnDef } from "@tanstack/react-table";
import type { CampaignTeam } from "../../types";

export function ParticipantsPage() {
  const { campaign } = useCampaign();
  return <ParticipantsContent key={campaign.id} />;
}

function ParticipantsContent() {
  const {
    campaign,
    refresh,
    refreshing: rosterPending,
    error: rosterError,
  } = useCampaign();
  const [renaming, setRenaming] = useState<CampaignTeam>();
  const [newName, setNewName] = useState("");
  const [creating, setCreating] = useState(false);
  const [importing, setImporting] = useState(false);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [creationKey, setCreationKey] = useState(() => crypto.randomUUID());
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<Error>();
  const [joinTokens, setJoinTokens] = useState<Record<string, TeamInvitation>>(
    {},
  );
  const [visibleTokens, setVisibleTokens] = useState<Record<string, boolean>>(
    {},
  );
  const [exportMessage, setExportMessage] = useState("");
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [exportTargets, setExportTargets] = useState<string[]>();
  const exportBusy = useRef(false);
  const [now, setNow] = useState(() => Date.now());
  const [confirming, setConfirming] = useState<{
    team: CampaignTeam;
    kind: "token" | "sessions";
  }>();
  const enrollmentReason = enrollmentBlockReason(campaign, now);
  const teams = campaign.teams;
  const teamIDs = new Set(teams.map((team) => team.id));
  const awaitingRoster = Object.keys(joinTokens).some((id) => !teamIDs.has(id));
  const exportBlocked = rosterPending || !!rosterError || awaitingRoster;
  const tokenUnavailable =
    campaign.state === "archived" ||
    now >= Date.parse(campaign.window_close_at);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  function imported(result: ImportTeamsResult) {
    const expiresAt = new Date(
      Math.min(
        Date.now() + 24 * 3600 * 1000,
        Date.parse(campaign.window_close_at),
      ),
    ).toISOString();
    const invitations = Object.fromEntries(
      Object.entries(result.invitations ?? {}).map(([id, raw]) => [
        id,
        {
          token: window.location.origin + "/auth/activate#invitation=" + raw,
          expires_at: expiresAt,
        },
      ]),
    );
    setJoinTokens((current) => ({ ...current, ...invitations }));
    setVisibleTokens((current) => ({
      ...current,
      ...Object.fromEntries(Object.keys(invitations).map((id) => [id, false])),
    }));
    setExportMessage("");
    notify(`已导入 ${result.imported} / ${result.total} 支队伍`);
  }

  const selectedIDs = teams
    .filter((t) => selected[t.id] && t.activated === false)
    .map((t) => t.id);
  async function exportSelected() {
    if (exportBusy.current || !exportTargets?.length) return;
    exportBusy.current = true;
    setPending("batch-export");
    try {
      const result = await adminApi.post<{
        issued: {
          team_id: string;
          name: string;
          email: string;
          invitation: string;
          expires_at: string;
        }[];
        skipped: { team_id: string; reason: string }[];
      }>(`/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/invitations`, {
        team_ids: exportTargets,
      });
      const fresh = Object.fromEntries(
        result.issued.map((t) => [
          t.team_id,
          {
            token:
              window.location.origin +
              "/auth/activate#invitation=" +
              t.invitation,
            expires_at: t.expires_at,
          },
        ]),
      );
      setJoinTokens((current) => {
        const next = { ...current };
        for (const id of exportTargets) delete next[id];
        return { ...next, ...fresh };
      });
      if (result.issued.length) {
        const roster = result.issued.map((t) => ({
          id: t.team_id,
          name: t.name,
          email: t.email,
        }));
        downloadInvitations(
          campaign.id,
          invitationCSV(roster, fresh, Date.now()).csv,
        );
      }
      const reasons: Record<string, string> = {
        activated: "已激活",
        account_not_approved: "账号未批准",
        existing_credential: "存在登录凭据",
      };
      const skipped = result.skipped
        .map(
          (t) =>
            `${teams.find((team) => team.id === t.team_id)?.name ?? t.team_id}（${reasons[t.reason] ?? "状态不符合"}）`,
        )
        .join("、");
      setExportMessage(
        `已签发并导出 ${result.issued.length} 队，跳过 ${result.skipped.length} 队。${skipped ? `跳过：${skipped}。` : ""}再次签发会使上一批未使用邀请失效。`,
      );
      setSelected({});
      refresh();
    } catch {
      throw new Error(
        "签发或下载未完成，结果可能已提交。请核对后再操作；再次签发会使上一批未使用邀请失效。",
      );
    } finally {
      exportBusy.current = false;
      setPending(undefined);
    }
  }

  async function issueToken(teamId: string) {
    if (tokenUnavailable || Date.now() >= Date.parse(campaign.window_close_at))
      throw new Error("比赛已结束，无法生成激活邀请");
    const result = await adminApi.post<{
      invitation: string;
      expires_at: string;
    }>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(teamId)}/invitations`,
    );
    setJoinTokens((current) => ({
      ...current,
      [teamId]: {
        token:
          window.location.origin +
          "/auth/activate#invitation=" +
          result.invitation,
        expires_at: result.expires_at,
      },
    }));
    setVisibleTokens((current) => ({ ...current, [teamId]: false }));
    notify("领取链接已生成");
  }

  const columns = useMemo<ColumnDef<CampaignTeam, unknown>[]>(
    () => [
      {
        id: "selection",
        header: ({ table }) => {
          const eligible = (
            rows: ReturnType<typeof table.getRowModel>["rows"],
          ) =>
            rows
              .filter((r) => r.original.activated === false)
              .map((r) => r.original.id);
          const pageIDs = eligible(table.getRowModel().rows);
          return (
            <div className="flex flex-wrap items-center gap-2">
              <input
                type="checkbox"
                aria-label="选择当前页未激活队伍"
                disabled={!!pending || !pageIDs.length}
                checked={
                  pageIDs.length > 0 && pageIDs.every((id) => selected[id])
                }
                onChange={(e) =>
                  setSelected((current) => ({
                    ...current,
                    ...Object.fromEntries(
                      pageIDs.map((id) => [id, e.target.checked]),
                    ),
                  }))
                }
              />
              <span>当前页</span>
            </div>
          );
        },
        cell: ({ row }) => (
          <input
            type="checkbox"
            aria-label={`选择 ${row.original.name}`}
            disabled={!!pending || row.original.activated !== false}
            checked={
              row.original.activated === false && !!selected[row.original.id]
            }
            onChange={(e) =>
              setSelected((current) => ({
                ...current,
                [row.original.id]: e.target.checked,
              }))
            }
          />
        ),
      },
      {
        accessorKey: "name",
        header: sortableColumn<CampaignTeam>("队伍"),
        cell: ({ row }) => (
          <div>
            <span className="font-medium">
              {row.original.name || row.original.id}
            </span>
            <Button
              variant="ghost"
              size="sm"
              aria-label={`修改 ${row.original.name || row.original.id}队名`}
              onClick={() => {
                setRenaming(row.original);
                setNewName(row.original.name);
                setError(undefined);
              }}
            >
              修改队名
            </Button>
            <p className="text-xs text-muted-foreground">
              {row.original.activated ? "已激活" : "待激活"}
            </p>
            {row.original.name && (
              <p className="font-mono text-xs text-muted-foreground">
                {row.original.id}
              </p>
            )}
          </div>
        ),
      },
      {
        accessorKey: "email",
        header: "邮箱",
        cell: ({ row }) => row.original.email || "未填写",
      },
      {
        id: "actions",
        header: "激活邀请",
        cell: ({ row }) => {
          const team = row.original;
          const token = activeInvitation(joinTokens[team.id], now);
          return (
            <div className="flex flex-wrap items-center gap-1">
              {token ? (
                <div className="flex items-center gap-1">
                  <span
                    className="w-28 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs"
                    title={visibleTokens[team.id] ? token.token : undefined}
                  >
                    {visibleTokens[team.id] ? token.token : "••••••••••••"}
                  </span>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label="复制邀请链接"
                    title="复制邀请链接"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(token.token);
                        notify("邀请链接 已复制");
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
                      visibleTokens[team.id] ? "隐藏邀请链接" : "显示邀请链接"
                    }
                    title={
                      visibleTokens[team.id] ? "隐藏邀请链接" : "显示邀请链接"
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
                        aria-label="重新生成邀请链接"
                        title={
                          tokenUnavailable
                            ? "比赛已结束，无法重新生成激活邀请"
                            : "重新生成邀请链接"
                        }
                        onClick={() => setConfirming({ team, kind: "token" })}
                      >
                        <RotateCcw />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent>
                      {tokenUnavailable
                        ? "比赛已结束，无法重新生成激活邀请"
                        : "重新生成邀请链接"}
                    </TooltipContent>
                  </Tooltip>
                </div>
              ) : (
                <>
                  <span className="text-xs text-muted-foreground">
                    原链接不可读取
                  </span>
                  <Tooltip>
                    <TooltipTrigger render={<span className="inline-flex" />}>
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={tokenUnavailable}
                        title={
                          tokenUnavailable
                            ? "比赛已结束，无法生成激活邀请"
                            : "生成邀请链接"
                        }
                        onClick={() => setConfirming({ team, kind: "token" })}
                      >
                        生成激活邀请
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent>
                      {tokenUnavailable
                        ? "比赛已结束，无法生成激活邀请"
                        : "生成邀请链接"}
                    </TooltipContent>
                  </Tooltip>
                </>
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
    ],
    [joinTokens, visibleTokens, tokenUnavailable, now, selected, pending],
  );

  return (
    <Page
      fillHeight
      title="队伍"
      description="管理本场比赛的参赛队伍与激活邀请。"
      actions={
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            disabled={
              !selectedIDs.length ||
              selectedIDs.length > 500 ||
              exportBlocked ||
              tokenUnavailable ||
              !!pending ||
              !["committed", "open"].includes(campaign.state)
            }
            onClick={() => setExportTargets([...selectedIDs])}
            title="为选中的未激活队伍重新签发并导出，旧邀请失效"
          >
            <Download data-icon="inline-start" />
            导出激活链接（{selectedIDs.length} 队）
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  disabled={!!enrollmentReason}
                  title={enrollmentReason}
                />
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
        </div>
      }
    >
      {enrollmentReason && (
        <p role="status" className="text-sm text-muted-foreground">
          {enrollmentReason}
        </p>
      )}
      <p className="text-sm text-muted-foreground">
        已选 {selectedIDs.length} 队（包含其他分页或筛选前选中的队伍），每次最多
        500
        队。导出会重新签发所选未激活队伍的邀请，旧链接失效；已激活和未选队伍不受影响。
      </p>
      {exportTargets && (
        <ActionConfirmation
          title="生成新邀请并导出"
          description={`将为所选 ${exportTargets.length} 队重新签发，旧邀请失效；已激活队伍跳过。邀请最多有效 24 小时且不晚于比赛结束。下载失败后再次操作会重新签发。`}
          action={exportSelected}
          onClose={() => setExportTargets(undefined)}
        />
      )}
      {exportMessage && <p role="status">{exportMessage}</p>}
      {awaitingRoster && (
        <p role="status">
          新队伍名单尚未同步，邀请已临时保留；同步完成后可导出。
          {!rosterPending && (
            <Button variant="outline" onClick={refresh}>
              同步名单
            </Button>
          )}
        </p>
      )}
      <AccessPanel />
      <DataTable<CampaignTeam, unknown>
        fillHeight
        data={teams}
        getRowId={(row) => row.id}
        columns={columns}
        filters={[{ id: "name", label: "队伍", placeholder: "筛选队伍名称" }]}
        toolbarActions={(table) => {
          const filteredIDs = table
            .getFilteredRowModel()
            .rows.filter((row) => row.original.activated === false)
            .map((row) => row.original.id);
          return (
            <>
              <Button
                size="sm"
                variant="outline"
                disabled={!!pending || !filteredIDs.length}
                onClick={() =>
                  setSelected((current) => ({
                    ...current,
                    ...Object.fromEntries(filteredIDs.map((id) => [id, true])),
                  }))
                }
              >
                选择全部筛选结果（{filteredIDs.length}）
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={!!pending || !selectedIDs.length}
                onClick={() => setSelected({})}
              >
                清空选择
              </Button>
            </>
          );
        }}
        emptyTitle="没有匹配的参赛队伍"
        emptyDescription="导入名单或新建队伍后，即可在这里发放登录凭证。"
      />
      <Dialog open={creating} onOpenChange={(v) => !pending && setCreating(v)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>新建队伍</DialogTitle>
            <DialogDescription>
              创建后生成一次性激活邀请；队伍确认激活后领取登录
              Token。请在离开页面前导出邀请。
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
                  {
                    name: name.trim(),
                    email: email.trim(),
                    idempotency_key: creationKey,
                  },
                );
                const teamToken = r.invitation
                  ? window.location.origin +
                    "/auth/activate#invitation=" +
                    r.invitation
                  : undefined;
                const expiresAt = new Date(
                  Date.now() + 24 * 3600 * 1000,
                ).toISOString();
                if (teamToken && expiresAt) {
                  setJoinTokens((current) => ({
                    ...current,
                    [r.team_id]: { token: teamToken, expires_at: expiresAt },
                  }));
                  setVisibleTokens((current) => ({
                    ...current,
                    [r.team_id]: false,
                  }));
                }
                setCreating(false);
                setName("");
                setCreationKey(crypto.randomUUID());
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
                <FieldDescription>
                  必填；系统会生成固定队伍 ID。
                </FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="team-email">辅助邮箱</FieldLabel>
                <Input
                  id="team-email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  type="email"
                />
                <FieldDescription>
                  仅作联系信息，平台不发送邮件或提供邮箱恢复。
                </FieldDescription>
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
      <Dialog
        open={!!renaming}
        onOpenChange={(open) => {
          if (!open && !pending) setRenaming(undefined);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>修改队名</DialogTitle>
            <DialogDescription>
              仅修改展示名称；队伍 ID、成绩、席位和环境不变。
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!renaming || pending) return;
              setPending("rename");
              setError(undefined);
              try {
                await adminApi.patch(
                  `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/${encodeURIComponent(renaming.id)}`,
                  { name: newName.trim(), expected_name: renaming.name },
                );
                setRenaming(undefined);
                refresh();
                notify("队名已更新");
              } catch (e) {
                setError(e instanceof Error ? e : new Error(String(e)));
              } finally {
                setPending(undefined);
              }
            }}
          >
            <Field>
              <FieldLabel htmlFor="rename-team">队名</FieldLabel>
              <Input
                id="rename-team"
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
              />
            </Field>
            {error && <Failure error={error} />}
            <Button type="submit" disabled={!!pending || !newName.trim()}>
              保存队名
            </Button>
          </form>
        </DialogContent>
      </Dialog>
      <ImportDialog
        open={importing}
        onOpenChange={setImporting}
        onImported={imported}
        blockedReason={enrollmentReason}
      />
      {confirming && (
        <ActionConfirmation
          key={`${confirming.team.id}:${confirming.kind}`}
          title={`${confirming.kind === "token" ? "重置访问凭据并生成邀请" : "撤销全部队伍登录会话"}：${confirming.team.name || confirming.team.id}？`}
          description={
            confirming.kind === "token"
              ? "该队伍之前的登录 Token、相关会话和 Agent 凭据将立即失效。新激活邀请仅在本页展示，请自行分发。"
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
