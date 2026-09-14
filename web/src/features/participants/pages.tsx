import { useResource } from "../../hooks/use-resource";
import { useAuthSession } from "../auth/session";
import { useState } from "react";
import { useCampaign, campaignUrl } from "../campaigns/context";
import { adminApi } from "../../lib/api";
import type {
  AddTeamResult,
  ImportTeamsResult,
  AccessCodeResult,
  TokenResult,
} from "../../types";
import {
  Page,
  ResourceState,
  Blank,
  LinkButton,
  CopyValue,
  Failure,
  Confirm,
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
import { DataTable, sortableColumn } from "../../components/data-table";
import type { ColumnDef } from "@tanstack/react-table";
import type { CampaignTeam } from "../../types";

export function ParticipantsPage() {
  const { campaign, refresh } = useCampaign();
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<Error>();
  const [credential, setCredential] = useState<{
    name: string;
    token: string;
  }>();
  const teams = campaign.teams;
  async function token(teamId: string, name: string) {
    setPending(teamId);
    setError(undefined);
    try {
      const r = await adminApi.post<TokenResult>("/v1/admin/tokens", {
        campaign_id: campaign.id,
        team_id: teamId,
      });
      setCredential({ name, token: r.token });
    } catch (e) {
      setError(e as Error);
    } finally {
      setPending(undefined);
    }
  }
  return (
    <Page
      title="参赛队伍"
      description="查看名单并发放队伍登录凭证。批量导入时，每个学号对应一支队伍。"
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
      {error && <Failure error={error} />}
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
              enableSorting: false,
              enableColumnFilter: false,
              header: "接入",
              cell: ({ row }) => (
                <Button
                  variant="outline"
                  disabled={!!pending}
                  onClick={() =>
                    token(row.original.id, row.original.name || row.original.id)
                  }
                >
                  {pending === row.original.id ? "获取中…" : "获取登录凭证"}
                </Button>
              ),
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
              创建后会返回该队伍的登录凭证。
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
                setCreating(false);
                setName("");
                setCredential({ name: r.name || r.team_id, token: r.token });
                refresh();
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
      <Dialog
        open={!!credential}
        onOpenChange={(v) => !v && setCredential(undefined)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{credential?.name} · 登录凭证</DialogTitle>
            <DialogDescription>
              仅向该队伍成员分发。选手可在比赛入口粘贴凭证登录。
            </DialogDescription>
          </DialogHeader>
          {credential && (
            <CopyValue value={credential.token} label="复制登录凭证" />
          )}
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
  const auth = useAuthSession();
  const { campaign } = useCampaign();
  const codeResource = useResource(`access-code:${campaign.id}`, () =>
    adminApi.get<AccessCodeResult>(
      `/v1/campaigns/${encodeURIComponent(campaign.id)}/access-code`,
    ),
  );
  const code = codeResource.data?.access_code;
  const url = `${window.location.origin}/?campaign=${encodeURIComponent(campaign.id)}`;
  return (
    <Page
      title="参赛准入"
      description="向参赛队伍分发比赛入口和登录凭证。比赛链接只用于定位比赛，不包含身份信息。"
    >
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>参赛链接</CardTitle>
            <CardDescription>选手登录后会进入这场比赛。</CardDescription>
          </CardHeader>
          <CardContent>
            <CopyValue value={url} label="复制参赛链接" />
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>登录凭证</CardTitle>
            <CardDescription>
              {auth.enabled
                ? "支持学校统一认证，也可使用队伍凭证登录。"
                : "使用队伍凭证登录。"}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <p className="text-sm leading-6 text-muted-foreground">
              到参赛队伍页面获取各队伍的凭证，分别发送给对应成员。
            </p>
            <LinkButton
              to={campaignUrl(campaign.id, "participants")}
              variant="outline"
            >
              管理队伍凭证
            </LinkButton>
          </CardContent>
        </Card>
      </div>
      <Card className="max-w-3xl">
        <CardHeader>
          <CardTitle>比赛码</CardTitle>
          <CardDescription>
            同一比赛码可供多个用户加入，刷新后仍可查看。比赛结束后停止接受新加入。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <Alert>
            <AlertTitle>
              {auth.enabled ? "统一认证后凭码入队" : "比赛码自助入队尚未启用"}
            </AlertTitle>
            <AlertDescription>
              {auth.enabled
                ? "未导入名单的同学可先完成学校统一认证，再输入比赛码加入。比赛结束后无法凭码加入。"
                : "请先配置统一认证。当前可使用队伍登录凭证参赛。"}
            </AlertDescription>
          </Alert>
          <ResourceState resource={codeResource}>
            {code ? (
              <CopyValue value={code} label="复制比赛码" />
            ) : (
              <p className="text-sm text-muted-foreground">
                {codeResource.data?.needs_reset
                  ? "旧版比赛码仅存有哈希，无法恢复显示。原码仍可使用；明确重置一次后，新码会持续显示。"
                  : "尚未生成比赛码。"}
              </p>
            )}
            <div>
              <Confirm
                label={
                  codeResource.data?.configured ? "重置比赛码" : "生成比赛码"
                }
                title="生成新的比赛码？"
                description="重置会使旧码失效，已加入队伍不受影响。新码将持续显示。"
                action={async () => {
                  await adminApi.post<AccessCodeResult>(
                    `/v1/campaigns/${encodeURIComponent(campaign.id)}/access-code${codeResource.data?.configured ? "/reset" : ""}`,
                  );
                  codeResource.refresh();
                }}
              />
            </div>
          </ResourceState>
        </CardContent>
      </Card>
    </Page>
  );
}
