import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import { LoginShell } from "../../components/login-shell";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Field, FieldGroup, FieldLabel } from "../../components/ui/field";
import { Skeleton } from "../../components/ui/skeleton";
import { Failure } from "../../components/page";
import { useAuthSession, type Membership } from "./session";

const errors: Record<string, string> = {
  expired: "登录请求已过期或已被使用，请重新登录。",
  denied: "你取消了授权，可以重新尝试。",
  invalid: "授权回调不完整，请重新登录。",
  identity: "无法验证统一认证身份，请检查授权范围及学号字段配置。",
  account: "账号绑定失败，请联系管理员。",
  unavailable: "统一认证暂不可用，请稍后重试。",
};
export function AuthContinue() {
  const auth = useAuthSession();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const [code, setCode] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const returnTo = params.get("return_to") ?? "";
  let targetID: string | null = null;
  try {
    const targetURL = new URL(returnTo || "/", window.location.origin);
    const requested =
      targetURL.origin === window.location.origin
        ? (targetURL.pathname.match(/^\/campaigns\/([^/]+)/)?.[1] ??
          targetURL.searchParams.get("campaign"))
        : null;
    targetID = requested ? decodeURIComponent(requested) : null;
  } catch {
    /* Ignore invalid return targets. */
  }
  const memberships = auth.memberships ?? [];
  const preferred = targetID
    ? memberships.find((m) => m.campaign_id === targetID)
    : memberships.length === 1
      ? memberships[0]
      : undefined;
  const isAdmin =
    auth.user?.role === "admin" || auth.user?.role === "super_admin";
  const callbackError = params.get("error");
  const isLocal = auth.mode === "local";

  const refreshSession = auth.refresh;
  const select = useCallback(
    async (membership: Pick<Membership, "campaign_id" | "team_id">) => {
      setPending(true);
      setError(undefined);
      try {
        const result = await api.post<{ redirect: string }>("/auth/select", {
          campaign_id: membership.campaign_id,
          team_id: membership.team_id,
        });
        refreshSession();
        window.location.assign(result.redirect);
      } catch (e) {
        setError(e instanceof Error ? e : new Error(String(e)));
        setPending(false);
      }
    },
    [refreshSession],
  );
  const userID = auth.user?.id;
  const preferredCampaign = preferred?.campaign_id;
  const preferredTeam = preferred?.team_id;
  const choose = params.get("choose") === "1";
  useEffect(() => {
    if (callbackError || auth.loading || !userID) return;
    if (isAdmin) {
      navigate("/admin", { replace: true });
      return;
    }
    if (preferredCampaign && preferredTeam && !choose)
      void select({ campaign_id: preferredCampaign, team_id: preferredTeam });
  }, [
    auth.loading,
    userID,
    isAdmin,
    preferredCampaign,
    preferredTeam,
    callbackError,
    choose,
    navigate,
    select,
  ]);

  if (auth.loading)
    return (
      <div className="mx-auto max-w-md p-6">
        <Skeleton className="h-64 w-full" aria-label="正在读取登录状态" />
      </div>
    );
  return (
    <LoginShell
      subtitle={isLocal ? "本地管理员" : "统一认证"}
      title={
        auth.user
          ? `你好，${auth.user.name || auth.user.student_id || auth.user.id}`
          : "继续登录"
      }
      description={
        auth.user
          ? "选择已加入的比赛，或输入管理员提供的比赛码。"
          : isLocal
            ? "管理员登录"
            : "使用学校账号验证身份后继续。"
      }
    >
      <div className="flex flex-col gap-4">
        {callbackError && (
          <Failure
            error={
              new Error(errors[callbackError] ?? "登录未完成，请重新尝试。")
            }
          />
        )}
        {auth.error && <Failure error={auth.error} retry={auth.refresh} />}
        {!auth.user || callbackError ? (
          <>
            {isLocal ? (
              <form
                className="flex flex-col gap-3"
                onSubmit={async (event) => {
                  event.preventDefault();
                  setPending(true);
                  setError(undefined);
                  try {
                    await api.post("/auth/local/login", { username, password });
                    setPassword("");
                    window.location.assign("/admin");
                  } catch (e) {
                    setError(e instanceof Error ? e : new Error(String(e)));
                    setPending(false);
                  }
                }}
              >
                {error && <Failure error={error} />}
                <Field>
                  <FieldLabel htmlFor="local-username">管理员用户名</FieldLabel>
                  <Input
                    id="local-username"
                    autoComplete="username"
                    value={username}
                    onChange={(event) => setUsername(event.target.value)}
                    required
                    disabled={pending}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="local-password">管理员密码</FieldLabel>
                  <Input
                    id="local-password"
                    type="password"
                    autoComplete="current-password"
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    required
                    disabled={pending}
                  />
                </Field>
                <Button type="submit" disabled={pending}>
                  登录
                </Button>
              </form>
            ) : (
              <Button
                nativeButton={false}
                role="link"
                render={
                  <a
                    href={`/auth/oauth/login?return_to=${encodeURIComponent(returnTo)}`}
                  />
                }
              >
                重新统一认证登录
              </Button>
            )}
            <form
              className="flex flex-col gap-3 border-t pt-4"
              onSubmit={async (event) => {
                event.preventDefault();
                setPending(true);
                setError(undefined);
                try {
                  const result = await api.post<{ campaign_id: string }>(
                    "/auth/team/join",
                    { token: code },
                  );
                  window.location.assign(
                    `/campaigns/${encodeURIComponent(result.campaign_id)}/challenges`,
                  );
                } catch (e) {
                  setError(e instanceof Error ? e : new Error(String(e)));
                  setPending(false);
                }
              }}
            >
              <Field>
                <FieldLabel htmlFor="team-token">队伍加入 token</FieldLabel>
                <Input
                  id="team-token"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  placeholder="粘贴管理员提供的 token"
                  required
                  disabled={pending}
                />
              </Field>
              <Button type="submit" disabled={pending}>
                使用队伍 token 登录
              </Button>
            </form>
          </>
        ) : (
          <>
            {error && <Failure error={error} />}
            {memberships.map((m) => (
              <Button
                key={`${m.campaign_id}:${m.team_id}`}
                disabled={pending}
                variant="outline"
                onClick={() => select(m)}
              >
                {m.campaign_name} · {m.team_name || m.team_id}
              </Button>
            ))}
            {pending && (
              <p className="text-sm text-muted-foreground">正在进入比赛…</p>
            )}
            {targetID && !preferred && (
              <p className="text-sm text-muted-foreground">
                你尚未加入链接中的比赛，请输入该比赛的准入码。
              </p>
            )}
            {!isLocal && (
              <form
                className="flex flex-col gap-4"
                onSubmit={async (event) => {
                  event.preventDefault();
                  setPending(true);
                  setError(undefined);
                  try {
                    const result = await api.post<{ redirect: string }>(
                      "/auth/oauth/join",
                      { access_code: code, campaign_id: targetID ?? "" },
                    );
                    auth.refresh();
                    window.location.assign(result.redirect);
                  } catch (e) {
                    setError(e instanceof Error ? e : new Error(String(e)));
                    setPending(false);
                  }
                }}
              >
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="access-code">比赛码</FieldLabel>
                    <Input
                      id="access-code"
                      value={code}
                      onChange={(e) => setCode(e.target.value)}
                      placeholder="输入管理员提供的比赛码"
                      required
                      disabled={pending}
                    />
                  </Field>
                </FieldGroup>
                <Button type="submit" disabled={pending}>
                  加入比赛
                </Button>
              </form>
            )}
            <Button
              variant="ghost"
              disabled={pending}
              onClick={async () => {
                try {
                  await auth.logout();
                  window.location.assign("/");
                } catch (e) {
                  setError(e instanceof Error ? e : new Error(String(e)));
                }
              }}
            >
              退出当前账号
            </Button>
          </>
        )}
        <Link
          to="/"
          className="text-center text-sm text-muted-foreground hover:underline"
        >
          返回入口
        </Link>
      </div>
    </LoginShell>
  );
}
