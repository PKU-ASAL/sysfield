import { useId, useState } from "react";
import { api } from "../../lib/api";
import { errorMessage } from "../../lib/errors";
import { notify } from "../../lib/notify";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";

type Config = { publisher: string; accept_until: string };
function localTime(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}
export function BScoreConfig({
  campaignId,
  config,
  onSaved,
}: {
  campaignId: string;
  config?: Config;
  onSaved: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [publisher, setPublisher] = useState("");
  const [until, setUntil] = useState("");
  const [baseline, setBaseline] = useState({ publisher: "", until: "" });
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const id = useId();
  const changed =
    publisher.trim() !== baseline.publisher || until !== baseline.until;
  return (
    <>
      <Button
        variant="outline"
        onClick={() => {
          const initial = {
            publisher: config?.publisher ?? "",
            until: localTime(config?.accept_until),
          };
          setPublisher(initial.publisher);
          setUntil(initial.until);
          setBaseline(initial);
          setError("");
          setOpen(true);
        }}
      >
        {config ? "编辑 B 榜配置" : "配置 B 榜"}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (!pending) setOpen(value);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>B 榜服务配置</DialogTitle>
            <DialogDescription>
              指定发布服务身份和接收截止时间，不直接修改成绩。
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
            onSubmit={async (event) => {
              event.preventDefault();
              setPending(true);
              setError("");
              try {
                const date = new Date(until);
                if (!publisher.trim() || !Number.isFinite(date.getTime()))
                  throw new Error("请填写服务身份和有效的截止时间");
                await api.post(
                  `/v1/campaigns/${encodeURIComponent(campaignId)}/b-score/config`,
                  {
                    publisher: publisher.trim(),
                    accept_until:
                      until === baseline.until && config
                        ? config.accept_until
                        : date.toISOString(),
                  },
                );
                notify("B 榜配置已保存");
                setOpen(false);
                onSaved();
              } catch (e) {
                setError(errorMessage(e));
              } finally {
                setPending(false);
              }
            }}
          >
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor={`${id}-publisher`}>
                  发布服务身份
                </FieldLabel>
                <Input
                  id={`${id}-publisher`}
                  value={publisher}
                  onChange={(e) => setPublisher(e.target.value)}
                  maxLength={80}
                  required
                  disabled={pending}
                />
                <FieldDescription>须与服务凭据中的身份一致。</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor={`${id}-until`}>接收截止时间</FieldLabel>
                <Input
                  id={`${id}-until`}
                  type="datetime-local"
                  value={until}
                  onChange={(e) => setUntil(e.target.value)}
                  required
                  disabled={pending}
                />
                <FieldDescription>
                  使用本地时区{" "}
                  {Intl.DateTimeFormat().resolvedOptions().timeZone}
                  ，不得早于比赛结束。
                </FieldDescription>
              </Field>
            </FieldGroup>
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={pending}
                onClick={() => setOpen(false)}
              >
                取消
              </Button>
              <Button type="submit" disabled={pending || !changed}>
                {pending ? "保存中…" : "保存配置"}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
