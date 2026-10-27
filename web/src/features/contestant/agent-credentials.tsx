import { errorMessage } from "../../lib/errors";
import { useState } from "react";
import { Copy, KeyRound, Trash2 } from "lucide-react";
import { adminApi as api } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "../../components/ui/dialog";
import { notify } from "../../lib/notify";

type Credential = {
  id: string;
  name: string;
  expires_at: string;
  revoked_at?: string;
};
export function AgentCredentials({
  assignmentId,
  disabled,
  purpose = "flags",
}: {
  assignmentId: string;
  disabled: boolean;
  purpose?: "flags" | "export";
}) {
  const exporting = purpose === "export";
  const title = exporting ? "归档导出凭据" : "Agent 提交凭据";
  const path = `/v1/credentials?assignment_id=${encodeURIComponent(assignmentId)}`;
  const list = useResource(path, () =>
    api.get<{ credentials: Credential[] }>(path),
  );
  const [secret, setSecret] = useState<string>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  async function create() {
    setPending(true);
    setError(undefined);
    try {
      const result = await api.post<{ token: string }>("/v1/credentials", {
        name: exporting ? "观测归档导出" : "赛题 Agent",
        ...(exporting ? { scopes: ["observations:export"] } : {}),
        assignment_id: assignmentId,
      });
      setSecret(result.token);
      list.refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPending(false);
    }
  }
  async function revoke(id: string) {
    setPending(true);
    setError(undefined);
    try {
      await api.del(`/v1/credentials/${encodeURIComponent(id)}`);
      list.refresh();
      notify("凭据已撤销");
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPending(false);
    }
  }
  return (
    <section className="flex flex-col gap-3 border-t pt-3" aria-label={title}>
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0">
          <p className="text-sm font-medium">{title}</p>
          <p className="text-xs text-muted-foreground">
            {exporting
              ? "仅允许导出当前授权赛题的观测归档，无计分和环境写入权限。环境重置后需重新创建；席位撤销后立即失效。"
              : "仅允许向当前赛题提交 flag；重置环境后需要重新创建。"}
          </p>
        </div>
        <Button
          size="sm"
          variant="outline"
          disabled={disabled || pending}
          onClick={create}
        >
          <KeyRound />
          {exporting ? "创建只读导出凭据" : "创建凭据"}
        </Button>
      </div>
      {(error || list.error) && (
        <p role="alert" className="text-sm text-destructive">
          {error || errorMessage(list.error)}
        </p>
      )}
      <ul className="flex max-h-40 flex-col gap-2 overflow-y-auto">
        {list.data?.credentials
          ?.filter(
            (c) => !c.revoked_at && Date.parse(c.expires_at) > Date.now(),
          )
          .map((c) => (
            <li
              key={c.id}
              className="flex items-center justify-between gap-3 text-sm"
            >
              <div className="min-w-0">
                <p className="truncate">{c.name}</p>
                <p className="text-xs text-muted-foreground">
                  到期 {new Date(c.expires_at).toLocaleString()}
                </p>
              </div>
              <Button
                size="icon-sm"
                variant="ghost"
                disabled={pending}
                aria-label={`撤销 ${c.name}`}
                onClick={() => revoke(c.id)}
              >
                <Trash2 />
              </Button>
            </li>
          ))}
      </ul>
      <Dialog
        open={!!secret}
        onOpenChange={(open) => {
          if (!open) setSecret(undefined);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {exporting ? "保存只读导出凭据" : "保存 Agent 凭据"}
            </DialogTitle>
            <DialogDescription>
              {exporting
                ? "仅显示一次。下载凭据文件供命令行使用；不是队伍登录 Token。不要分享、提交到仓库或放入赛题环境。导出完成后可在本页撤销。"
                : "仅显示一次。配置到运行 Agent 的本地环境变量 CYBERFIELD_API_TOKEN，不要放入赛题环境、日志或代码仓库。"}
            </DialogDescription>
          </DialogHeader>
          {exporting && (
            <Button
              onClick={() => {
                const url = URL.createObjectURL(
                  new Blob([secret + "\n"], { type: "text/plain" }),
                );
                const link = document.createElement("a");
                link.href = url;
                link.download = `cyberfield-export-${assignmentId}.token`;
                link.click();
                setTimeout(() => URL.revokeObjectURL(url), 1000);
              }}
            >
              下载凭据文件
            </Button>
          )}
          <div className="flex items-center gap-2">
            <Input
              type={exporting ? "password" : "text"}
              readOnly
              value={secret || ""}
              aria-label={exporting ? "归档 API token" : "Agent API token"}
            />
            <Button
              variant="outline"
              size="icon"
              aria-label="复制凭据"
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(secret || "");
                  notify("已复制");
                } catch {
                  notify("复制失败，请手动复制");
                }
              }}
            >
              <Copy />
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}
