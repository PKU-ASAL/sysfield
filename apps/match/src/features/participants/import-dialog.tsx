import { enrollmentBlockReason } from "./enrollment";
import { useState } from "react";
import { Copy } from "lucide-react";
import { useCampaign } from "../campaigns/context";
import { adminApi } from "../../lib/api";
import type { ImportTeamsResult, PreviewTeamsResult } from "../../types";
import { Failure } from "../../components/page";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";

export function ImportDialog({
  open,
  onOpenChange,
  blockedReason,
}: {
  open: boolean;
  blockedReason?: string;
  onOpenChange: (open: boolean) => void;
}) {
  const { campaign, refresh } = useCampaign();
  const [csv, setCsv] = useState("");
  const [importKey, setImportKey] = useState(() => crypto.randomUUID());
  const [step, setStep] = useState<"input" | "preview" | "result">("input");
  const [result, setResult] = useState<ImportTeamsResult>();
  const [preview, setPreview] = useState<PreviewTeamsResult>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const rows = preview?.rows ?? [];
  function changeOpen(next: boolean) {
    if (pending) return;
    onOpenChange(next);
    if (!next) {
      setCsv("");
      setImportKey(crypto.randomUUID());
      setStep("input");
      setResult(undefined);
      setPreview(undefined);
      setError(undefined);
    }
  }
  async function previewRoster() {
    setPending(true);
    setError(undefined);
    try {
      const parsed = await adminApi.post<PreviewTeamsResult>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/import/preview`,
        { csv, idempotency_key: importKey },
      );
      setPreview(parsed);
      setStep("preview");
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }
  async function submit() {
    const reason = enrollmentBlockReason(campaign, Date.now());
    if (reason) {
      setError(new Error(reason));
      return;
    }
    setPending(true);
    setError(undefined);
    try {
      const r = await adminApi.post<ImportTeamsResult>(
        `/v1/campaigns/${encodeURIComponent(campaign.id)}/teams/import`,
        { csv, idempotency_key: importKey },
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
              ? "粘贴名单或上传 CSV / TXT 文件；每行“队名,邮箱”，建立一支队伍。"
              : step === "preview"
                ? `检查 ${rows.length} 行名单后确认导入。最终结果以服务端返回为准。`
                : "请检查导入结果和新生成的激活邀请链接。"}
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-h-0 flex-col gap-4">
          {blockedReason && <p role="status">{blockedReason}</p>}
          {error && <Failure error={error} />}
          {step === "input" && (
            <>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="csv-text">队伍名单</FieldLabel>
                  <Textarea
                    id="csv-text"
                    value={csv}
                    onChange={(e) => {
                      setCsv(e.target.value);
                      setImportKey(crypto.randomUUID());
                    }}
                    placeholder={"队名,邮箱\n第一队,team@example.com"}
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
                  disabled={pending || !csv.trim()}
                  onClick={previewRoster}
                >
                  {pending ? "正在解析…" : "预览导入"}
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
                      <TableHead>序号</TableHead>
                      <TableHead>辅助邮箱</TableHead>
                      <TableHead>队名</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {rows.map((r, index) => (
                      <TableRow key={`${r.email}:${index}`}>
                        <TableCell>{index + 1}</TableCell>
                        <TableCell>{r.email}</TableCell>
                        <TableCell>{r.name || "未填写"}</TableCell>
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
                  disabled={pending || !rows.length || !!blockedReason}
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
                    ? "部分队伍或凭据未完成，请根据下方原因处理；已创建队伍无需重新导入。"
                    : "名单已导入，可以返回队伍页面发放激活邀请链接。"}
                </AlertDescription>
              </Alert>
              {result.failures?.map((failure, i) => (
                <p key={i} className="break-words text-sm text-destructive">
                  {failure}
                </p>
              ))}
              {result.invitations &&
                Object.keys(result.invitations).length > 0 && (
                  <div className="flex flex-col gap-2 rounded-md border p-3">
                    <p className="text-sm font-medium">
                      新生成的队伍激活邀请链接
                    </p>
                    {Object.entries(
                      Object.fromEntries(
                        Object.entries(result.invitations).map(([id, raw]) => [
                          id,
                          window.location.origin +
                            "/auth/activate#invitation=" +
                            raw,
                        ]),
                      ),
                    ).map(([teamId, token]) => (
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
                    ))}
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
