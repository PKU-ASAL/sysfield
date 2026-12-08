import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api } from "../../lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Failure } from "../../components/page";
import { LoginShell } from "../../components/login-shell";

type Invitation = { name: string; team_id: string; expires_at: string };
export function TeamActivation() {
  const [invitation] = useState(() => {
    const value =
      new URLSearchParams(location.hash.slice(1)).get("invitation") ?? "";
    return value;
  });
  useEffect(() => {
    history.replaceState(null, "", location.pathname);
  }, []);
  const [info, setInfo] = useState<Invitation>();
  const [token, setToken] = useState("");
  const [campaignID, setCampaignID] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  async function perform(activate: boolean) {
    setPending(true);
    setError(undefined);
    try {
      if (activate) {
        const data = await api.post<{ token: string; campaign_id: string }>(
          "/auth/team/activate",
          { invitation },
        );
        setToken(data.token);
        setCampaignID(data.campaign_id);
      } else {
        setInfo(
          await api.post<Invitation>("/auth/team/invitation", { invitation }),
        );
      }
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }
  return (
    <LoginShell
      subtitle="参赛邀请"
      title="激活参赛账号"
      description="确认队伍后领取本场比赛的登录 Token。链接由管理员分发，邮箱仅为辅助信息。"
    >
      <div className="flex flex-col gap-4">
        {error && <Failure error={error} />}
        {!invitation ? (
          <p>邀请链接不完整，请联系管理员。</p>
        ) : token ? (
          <>
            <p>账号已激活，登录会话已建立，无需再次粘贴 Token。</p>
            <p>请保存 Token，关闭页面后无法再次查看；遗失请联系管理员重置。</p>
            <Input aria-label="队伍登录 Token" value={token} readOnly />
            <Button onClick={() => navigator.clipboard.writeText(token)}>
              复制 Token
            </Button>
            <Link
              reloadDocument
              to={`/campaigns/${encodeURIComponent(campaignID)}/challenges`}
            >
              进入比赛
            </Link>
          </>
        ) : info ? (
          <>
            <p>{info.name}</p>
            <p className="font-mono text-sm">{info.team_id}</p>
            <Button disabled={pending} onClick={() => void perform(true)}>
              确认激活并领取 Token
            </Button>
          </>
        ) : (
          <Button disabled={pending} onClick={() => void perform(false)}>
            查看邀请队伍
          </Button>
        )}
      </div>
    </LoginShell>
  );
}
