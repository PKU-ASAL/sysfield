import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import { LoginShell } from "../../components/login-shell";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Field, FieldLabel } from "../../components/ui/field";
import { Skeleton } from "../../components/ui/skeleton";
import { Failure } from "../../components/page";
import { useResource } from "../../hooks/use-resource";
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
    if (
      auth.user?.status === "approved" &&
      preferredCampaign &&
      preferredTeam &&
      !choose
    )
      void select({ campaign_id: preferredCampaign, team_id: preferredTeam });
  }, [
    auth.loading,
    userID,
    auth.user?.status,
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
          ? "选择比赛"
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
          </>
        ) : (
          <>
            {error && <Failure error={error} />}
            {!isLocal && (
              <CampaignChooser
                userID={auth.user.id}
                memberships={memberships}
                status={auth.user.status}
                pending={pending}
                select={select}
                onPending={setPending}
                onError={setError}
                refresh={auth.refresh}
              />
            )}
            {pending && (
              <p className="text-sm text-muted-foreground">正在进入比赛…</p>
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

interface AvailableCampaign {
  id: string;
  name: string;
  state: string;
  joined: boolean;
  assignment_count: number;
}

function CampaignChooser({
  userID,
  memberships,
  status,
  pending,
  select,
  onPending,
  onError,
  refresh,
}: {
  userID: string;
  memberships: Membership[];
  status?: string;
  pending: boolean;
  select: (
    membership: Pick<Membership, "campaign_id" | "team_id">,
  ) => Promise<void>;
  onPending: (pending: boolean) => void;
  onError: (error?: Error) => void;
  refresh: () => void;
}) {
  const [codes, setCodes] = useState<Record<string, string>>({});
  const campaigns = useResource(`contestant-campaigns:${userID}`, () =>
    api.get<{ campaigns: AvailableCampaign[] }>("/v1/contestant/campaigns"),
  );
  if (status === "suspended")
    return <p className="text-sm text-muted-foreground">账号已暂停</p>;
  if (campaigns.pending && !campaigns.data)
    return <Skeleton className="h-28 w-full" aria-label="正在读取比赛" />;
  if (campaigns.error)
    return <Failure error={campaigns.error} retry={campaigns.refresh} />;
  const items = campaigns.data?.campaigns ?? [];
  return (
    <div className="space-y-2">
      {status === "pending" && (
        <p className="text-sm text-muted-foreground">账号待管理员审批</p>
      )}
      {items.length === 0 && (
        <p className="text-sm text-muted-foreground">暂无可参加的比赛</p>
      )}
      {items.map((item) => {
        const membership = memberships.find((m) => m.campaign_id === item.id);
        return (
          <div
            key={item.id}
            className="flex items-center justify-between gap-3 border-b py-3"
          >
            <div className="min-w-0">
              <p className="font-medium break-words">{item.name}</p>
              <p className="text-xs text-muted-foreground">
                {item.joined
                  ? "已加入"
                  : item.state === "open"
                    ? "进行中"
                    : "报名中"}
              </p>
            </div>
            {membership ? (
              <Button
                variant="outline"
                disabled={pending}
                onClick={() => void select(membership)}
              >
                进入
              </Button>
            ) : (
              <Field className="max-w-xs">
                <FieldLabel htmlFor={`campaign-code-${item.id}`}>
                  比赛码
                </FieldLabel>
                <Input
                  id={`campaign-code-${item.id}`}
                  type="password"
                  autoComplete="off"
                  maxLength={256}
                  disabled={pending || status !== "approved"}
                  value={codes[`${userID}:${item.id}`] ?? ""}
                  onChange={(event) =>
                    setCodes((current) => ({
                      ...current,
                      [`${userID}:${item.id}`]: event.target.value,
                    }))
                  }
                />
                <Button
                  disabled={
                    !codes[`${userID}:${item.id}`]?.trim() ||
                    pending ||
                    status !== "approved" ||
                    !["open", "committed"].includes(item.state)
                  }
                  onClick={async () => {
                    onPending(true);
                    onError(undefined);
                    try {
                      await api.post(
                        `/v1/campaigns/${encodeURIComponent(item.id)}/join`,
                        { access_code: codes[`${userID}:${item.id}`] },
                      );
                      refresh();
                      window.location.assign(
                        `/campaigns/${encodeURIComponent(item.id)}/challenges`,
                      );
                    } catch (cause) {
                      onError(
                        cause instanceof Error
                          ? cause
                          : new Error(String(cause)),
                      );
                      onPending(false);
                    }
                  }}
                >
                  加入
                </Button>
              </Field>
            )}
          </div>
        );
      })}
    </div>
  );
}
