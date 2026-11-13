import { enrollmentBlockReason } from "./enrollment";
import { useState } from "react";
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
  onImported,
}: {
  open: boolean;
  blockedReason?: string;
  onImported: (result: ImportTeamsResult) => void;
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
  function changeOpen(next: boolean, completed = false) {
    if (pending && !completed) return;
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
      onImported(r);
      refresh();
      if (r.failures?.length) {
        setResult(r);
        setStep("result");
      } else {
        changeOpen(false, true);
      }
    } catch (e) {
      setError(e as Error);
    } finally {
      setPending(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(open) => changeOpen(open)}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>批量导入队伍</DialogTitle>
          <DialogDescription>
            {step === "input"
              ? "粘贴名单或上传 CSV / TXT 文件；每行“队名,邮箱”，建立一支队伍。"
              : step === "preview"
                ? `检查 ${rows.length} 行名单后确认导入。最终结果以服务端返回为准。`
                : "请检查未完成的行；成功创建的队伍和邀请已同步到队伍列表。"}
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
                          setImportKey(crypto.randomUUID());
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
                  {pending ? "导入中…" : "完成导入"}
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
