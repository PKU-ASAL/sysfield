import { matchLocation } from "../../lib/match-location";
import { UserError } from "../../lib/errors";
import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { api } from "../../lib/api";
import { LocalPasswordDialog } from "./local-password-dialog";
import { PasswordAccountForm } from "./password-form";
import { TeamTokenForm } from "./team-token-form";
import { LoginShell } from "../../components/login-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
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
        window.location.assign(matchLocation(result.redirect));
      } catch (e) {
        setError(e instanceof Error ? e : new Error(String(e)));
        setPending(false);
      }
    },
    [refreshSession],
  );
  const userID = auth.user?.id;
  const preferredCampaign = preferred?.waiting_for_pairing
    ? undefined
    : preferred?.campaign_id;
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
      subtitle={isLocal ? "账号登录" : "账号与统一认证"}
      title={
        auth.user
          ? `你好，${auth.user.name || auth.user.student_id || auth.user.id}`
          : "继续登录"
      }
      description={
        auth.user
          ? "选择比赛"
          : isLocal
            ? auth.local_registration_enabled === true
              ? "使用用户名和密码登录或注册。"
              : "使用用户名和密码登录。"
            : "使用用户名和密码，或通过学校账号认证。"
      }
    >
      <div className="flex flex-col gap-4">
        {callbackError && (
          <Failure
            error={
              new UserError(errors[callbackError] ?? "登录未完成，请重新尝试。")
            }
          />
        )}
        {auth.error && <Failure error={auth.error} retry={auth.refresh} />}
        {!auth.user || callbackError ? (
          <>
            <PasswordAccountForm
              registrationEnabled={auth.local_registration_enabled === true}
            />
            <TeamTokenForm returnTo={returnTo} />
            {!isLocal && (
              <Button
                nativeButton={false}
                role="link"
                render={
                  <a
                    href={`/auth/oauth/login?return_to=${encodeURIComponent(returnTo || "/")}`}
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
            {!isAdmin && auth.auth_method === "team_token" && auth.selected ? (
              <Link
                to={`/campaigns/${encodeURIComponent(auth.selected.campaign_id)}/challenges`}
              >
                进入已登录队伍的比赛
              </Link>
            ) : !isAdmin ? (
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
            ) : null}
            {auth.auth_method === "password" && <LocalPasswordDialog />}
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
  mode?: "offensive" | "adversarial";
  waiting_for_pairing?: boolean;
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
  const [visibleCodes, setVisibleCodes] = useState<Record<string, boolean>>({});
  const campaigns = useResource(
    `contestant-campaigns:${userID}`,
    () =>
      api.get<{ campaigns: AvailableCampaign[] }>("/v1/contestant/campaigns"),
    15000,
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
                {item.waiting_for_pairing
                  ? "已报名，等待管理员配对"
                  : item.joined
                    ? "已加入"
                    : item.state === "open"
                      ? "进行中"
                      : "报名中"}
              </p>
            </div>
            {membership ? (
              <Button
                variant="outline"
                disabled={pending || item.waiting_for_pairing}
                onClick={() => void select(membership)}
              >
                {item.waiting_for_pairing ? "等待配对" : "进入"}
              </Button>
            ) : (
              <Field className="max-w-xs">
                <FieldLabel htmlFor={`campaign-code-${item.id}`}>
                  比赛码
                </FieldLabel>
                <Input
                  id={`campaign-code-${item.id}`}
                  type={
                    visibleCodes[`${userID}:${item.id}`] ? "text" : "password"
                  }
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  aria-describedby={`campaign-code-help-${item.id}`}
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
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={pending || status !== "approved"}
                  aria-controls={`campaign-code-${item.id}`}
                  aria-pressed={!!visibleCodes[`${userID}:${item.id}`]}
                  onClick={() =>
                    setVisibleCodes((current) => ({
                      ...current,
                      [`${userID}:${item.id}`]:
                        !current[`${userID}:${item.id}`],
                    }))
                  }
                >
                  {visibleCodes[`${userID}:${item.id}`]
                    ? "隐藏比赛码"
                    : "显示比赛码"}
                </Button>
                <p
                  id={`campaign-code-help-${item.id}`}
                  className="text-xs text-muted-foreground"
                >
                  可直接粘贴管理员提供的比赛码，提交时忽略首尾空格。
                </p>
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
                        { access_code: codes[`${userID}:${item.id}`].trim() },
                      );
                      refresh();
                      window.location.assign(
                        item.mode === "adversarial"
                          ? "/auth/continue?choose=1"
                          : `/campaigns/${encodeURIComponent(item.id)}/challenges`,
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
