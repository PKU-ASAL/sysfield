import { UserError } from "../../lib/errors";
import { adminApi as api } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { notify } from "../../lib/notify";
import { Page, ResourceState, Refresh, Confirm } from "../../components/page";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ShieldAlert, Trash2 } from "lucide-react";
import type {
  ApiCredential,
  ContestantMe,
  PortalPackageResult,
} from "../../types";

export function ContestantPortalPackage({ me }: { me: ContestantMe }) {
  const path = `/v1/credentials`;
  const credentials = useResource(
    `portal-credentials:${me.campaign_id}:${me.team_id}`,
    () => api.get<{ credentials: ApiCredential[] }>(path),
    30000,
  );
  async function download() {
    const result = await api.post<PortalPackageResult>(
      "/v1/contestant/portal-package",
    );
    const encoded = result.bundle_zip_base64;
    if (!encoded) throw new UserError("SKILL 包内容缺失，请重试");
    const content = Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));
    const url = URL.createObjectURL(
      new Blob([content], { type: "application/zip" }),
    );
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = "sysfield-portal-package.zip";
    anchor.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    notify("平台使用 SKILL 包已开始下载");
    credentials.refresh();
  }
  async function revoke(id: string, name: string) {
    try {
      await api.del(`/v1/credentials/${encodeURIComponent(id)}`);
      notify(`已撤销 ${name}`);
      credentials.refresh();
    } catch (error) {
      notify(
        error instanceof Error ? error : new Error(String(error)),
        "error",
      );
    }
  }
  const active = (credentials.data?.credentials ?? []).filter(
    (credential) =>
      !credential.revoked_at &&
      Date.parse(credential.expires_at) > Date.now() &&
      credential.principal?.scopes?.includes("portal:read"),
  );
  return (
    <Page
      title="平台使用 SKILL"
      description="下载选手门户技能包：一个 sysfield-portal-ops skill，包含每个操作的说明和零依赖调用脚本。"
    >
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader>
            <CardTitle>下载平台使用 SKILL</CardTitle>
            <CardDescription>
              包内包含
              AGENTS.md、skills/sysfield-portal-ops（操作说明与零依赖脚本） 和
              .env，Agent 通过 .env 中的选手端操作凭据访问选手门户。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Alert variant="destructive">
              <ShieldAlert />
              <AlertTitle>SYSFIELD_PORTAL_TOKEN 不能外泄</AlertTitle>
              <AlertDescription>
                该凭据可以查看进度、切换赛题、下载接入包（含 WireGuard 私钥和
                flag 凭据）、提交 flag
                和申请重置。不要分享、提交到代码仓库、写入日志或放入赛题环境。泄露后立即在下方撤销。
              </AlertDescription>
            </Alert>
            <p className="text-sm text-muted-foreground">
              每次下载都会签发一个新的操作凭据；已经下载的旧凭据仍然有效，需要时可在下方单独撤销。
              SKILL 包只应保存在运行 Agent 的本机，不要上传到赛题环境。
            </p>
          </CardContent>
          <CardFooter>
            <Confirm
              label="下载平台使用 SKILL"
              title="签发新的选手端操作凭据？"
              description="将签发一个在比赛结束前有效的 SYSFIELD_PORTAL_TOKEN，并打包为 ZIP。旧凭据不会自动失效。"
              action={download}
            />
          </CardFooter>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>有效操作凭据</CardTitle>
            <CardDescription>
              只列出当前账号签发的选手端操作凭据。撤销后正在运行的 Agent
              会立即失去访问权限。
            </CardDescription>
            <CardAction>
              <Refresh resource={credentials} compact />
            </CardAction>
          </CardHeader>
          <CardContent>
            <ResourceState resource={credentials}>
              {active.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                  还没有有效的操作凭据。下载一次平台使用 SKILL 后会显示在这里。
                </p>
              ) : (
                <ul className="flex flex-col divide-y">
                  {active.map((credential) => (
                    <li
                      key={credential.id}
                      className="flex items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
                    >
                      <div className="min-w-0">
                        <p className="truncate text-sm font-medium">
                          {credential.name}
                        </p>
                        <p className="mt-1 text-xs text-muted-foreground">
                          到期{" "}
                          {new Date(credential.expires_at).toLocaleString(
                            "zh-CN",
                          )}
                        </p>
                      </div>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => revoke(credential.id, credential.name)}
                        aria-label={`撤销 ${credential.name}`}
                      >
                        <Trash2 data-icon="inline-start" />
                        撤销
                      </Button>
                    </li>
                  ))}
                </ul>
              )}
            </ResourceState>
          </CardContent>
          <CardFooter>
            <p className="text-xs text-muted-foreground">
              凭据只显示在下载的 ZIP
              中，网页端不会再次展示原文。丢失后请重新下载。
            </p>
          </CardFooter>
        </Card>
      </div>
    </Page>
  );
}
