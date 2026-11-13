import { validateNewPassword } from "./password-validation";
import { matchLocation } from "../../lib/match-location";
import { useState } from "react";
import { api } from "../../lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldLabel } from "@/components/ui/field";
import { Failure } from "../../components/page";

export function PasswordAccountForm({
  registrationEnabled,
}: {
  registrationEnabled: boolean;
}) {
  return (
    <PasswordAccountFields
      key={String(registrationEnabled)}
      registrationEnabled={registrationEnabled}
    />
  );
}

function PasswordAccountFields({
  registrationEnabled,
}: {
  registrationEnabled: boolean;
}) {
  const [register, setRegister] = useState(false);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [invitation, setInvitation] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const [message, setMessage] = useState("");
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={async (event) => {
        event.preventDefault();
        setPending(true);
        setError(undefined);
        setMessage("");
        try {
          if (register) {
            validateNewPassword(password);
            const result = await api.post<{ status: string }>(
              "/auth/local/register",
              { username, password, invitation },
            );
            setMessage(
              result.status === "approved"
                ? "注册成功，账号已批准，请登录。"
                : "注册成功，请登录查看审批状态，等待管理员批准。",
            );
            setRegister(false);
            setPassword("");
            setInvitation("");
          } else {
            const result = await api.post<{ redirect: string }>(
              "/auth/local/login",
              { username, password },
            );
            setPassword("");
            window.location.assign(matchLocation(result.redirect));
          }
        } catch (cause) {
          setError(cause instanceof Error ? cause : new Error(String(cause)));
        } finally {
          setPending(false);
        }
      }}
    >
      {error && <Failure error={error} />}
      {message && (
        <p role="status" className="text-sm">
          {message}
        </p>
      )}
      <Field>
        <FieldLabel htmlFor="local-username">用户名</FieldLabel>
        <Input
          id="local-username"
          autoComplete="username"
          value={username}
          onChange={(event) => setUsername(event.target.value)}
          required
          disabled={pending}
          minLength={2}
          maxLength={32}
          pattern="[a-z][a-z0-9_-]{1,31}"
        />
      </Field>
      {register && (
        <p className="text-xs text-muted-foreground">
          用户名为 2–32 位，以小写字母开头，可含数字、下划线和短横线。密码为
          16–1024 字节。
        </p>
      )}
      <Field>
        <FieldLabel htmlFor="local-password">密码</FieldLabel>
        <Input
          id="local-password"
          type="password"
          autoComplete={register ? "new-password" : "current-password"}
          value={password}
          onChange={(event) => setPassword(event.target.value)}
          required
          disabled={pending}
          maxLength={register ? undefined : 1024}
        />
      </Field>
      {register && (
        <Field>
          <FieldLabel htmlFor="registration-invitation">
            平台注册邀请码（可选）
          </FieldLabel>
          <Input
            id="registration-invitation"
            type="password"
            autoComplete="off"
            value={invitation}
            onChange={(event) => setInvitation(event.target.value)}
            disabled={pending}
            maxLength={256}
          />
          <p className="text-xs text-muted-foreground">
            无邀请码时等待管理员审批。此码不用于加入比赛。
          </p>
        </Field>
      )}
      <Button type="submit" disabled={pending}>
        {register ? "注册账号" : "登录"}
      </Button>
      {registrationEnabled && (
        <Button
          type="button"
          variant="ghost"
          disabled={pending}
          onClick={() => {
            setRegister(!register);
            setError(undefined);
            setMessage("");
            setPassword("");
            setInvitation("");
          }}
        >
          {register ? "已有账号，返回登录" : "注册新账号"}
        </Button>
      )}
      {!registrationEnabled && (
        <p className="text-sm text-muted-foreground">
          当前未开放自助注册，请联系管理员或使用队伍邀请激活。
        </p>
      )}
    </form>
  );
}
