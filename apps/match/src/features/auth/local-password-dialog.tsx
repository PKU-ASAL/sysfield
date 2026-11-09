import { validateNewPassword } from "./password-validation";
import { useState, type FormEvent } from "react";
import { KeyRound } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Field, FieldLabel } from "@/components/ui/field";
import { Failure } from "../../components/page";

export function LocalPasswordDialog() {
  const [open, setOpen] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    setPending(true);
    setError(undefined);
    try {
      validateNewPassword(newPassword);
      await api.post("/auth/local/password", {
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword("");
      setNewPassword("");
      window.location.assign("/auth/continue");
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error(String(cause)));
      setPending(false);
    }
  }

  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}>
        <KeyRound />
        修改密码
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>修改密码</DialogTitle>
          </DialogHeader>
          <form className="flex flex-col gap-4" onSubmit={submit}>
            {error && <Failure error={error} />}
            <Field>
              <FieldLabel htmlFor="local-current-password">当前密码</FieldLabel>
              <Input
                id="local-current-password"
                type="password"
                autoComplete="current-password"
                value={currentPassword}
                onChange={(event) => setCurrentPassword(event.target.value)}
                required
                disabled={pending}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="local-new-password">新密码</FieldLabel>
              <p
                id="new-password-hint"
                className="text-xs text-muted-foreground"
              >
                密码为 16–1024 字节。
              </p>
              <Input
                id="local-new-password"
                aria-describedby="new-password-hint"
                type="password"
                autoComplete="new-password"
                value={newPassword}
                onChange={(event) => setNewPassword(event.target.value)}
                required
                disabled={pending}
              />
            </Field>
            <Button type="submit" disabled={pending}>
              确认修改
            </Button>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
