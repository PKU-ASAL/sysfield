import { matchLocation } from "../../lib/match-location";
import { useState } from "react";
import { api } from "../../lib/api";
import type { ContestantMe } from "../../types";
import { Failure } from "../../components/page";
import { Button } from "@sysfield/ui/button";
import { Input } from "@sysfield/ui/input";
import { Field, FieldLabel } from "@sysfield/ui/field";

// Only return to an assignment present in the authenticated team's projection.
// Never use a supplied URL, campaign or requested role as an authorization grant.
export function teamLoginDestination(
  me: ContestantMe,
  returnTo: string,
): string {
  const base = `/campaigns/${encodeURIComponent(me.campaign_id)}`;
  const assignments = me.assignments.filter(
    (item) => !item.retired && ["red", "blue"].includes(item.seat_role ?? ""),
  );
  const seatPath = (item: (typeof assignments)[number]) =>
    `${base}/${item.seat_role === "blue" ? "observations" : "challenges"}/${encodeURIComponent(item.assignment_id)}`;
  // Accept only a root-relative, exact participant path; discard queries/hashes.
  if (returnTo.startsWith("/") && !returnTo.startsWith("//")) {
    try {
      const target = new URL(returnTo, window.location.origin);
      target.pathname = target.pathname.replace(/^\/match(?=\/)/, "");
      if (target.origin === window.location.origin) {
        const item = assignments.find(
          (item) =>
            target.pathname ===
              `${base}/challenges/${encodeURIComponent(item.assignment_id)}` ||
            target.pathname ===
              `${base}/observations/${encodeURIComponent(item.assignment_id)}`,
        );
        if (item) return seatPath(item);
        if (target.pathname === `${base}/challenges`)
          return `${base}/challenges`;
      }
    } catch {
      // Malformed destinations fall back to the authenticated team's own pages.
    }
  }
  return assignments.length === 1
    ? seatPath(assignments[0])
    : `${base}/challenges`;
}

export function TeamTokenForm({ returnTo }: { returnTo: string }) {
  const [token, setToken] = useState("");
  const [pending, setPending] = useState(false);
  const [joined, setJoined] = useState(false);
  const [error, setError] = useState<Error>();
  return (
    <form
      className="flex flex-col gap-3 border-t pt-4"
      onSubmit={async (event) => {
        event.preventDefault();
        if (pending) return;
        setPending(true);
        setError(undefined);
        try {
          if (!joined) {
            await api.post<{ campaign_id: string; team_id: string }>(
              "/auth/team/join",
              { token: token.trim() },
            );
            setToken("");
            setJoined(true);
          }
          const me = await api.get<ContestantMe>("/v1/contestant/me");
          window.location.assign(
            matchLocation(teamLoginDestination(me, returnTo)),
          );
        } catch (cause) {
          setError(cause instanceof Error ? cause : new Error(String(cause)));
        } finally {
          setPending(false);
        }
      }}
    >
      <h2 className="font-medium">队伍 Token 登录</h2>
      <p className="text-sm text-muted-foreground">
        红队和蓝队均可使用管理员签发的队伍
        Token。登录后按已分配席位进入赛题或观测页面；此 Token 不是比赛码或 API
        凭据。
      </p>
      {error && <Failure error={error} />}
      {joined ? (
        <p role="status" className="text-sm">
          队伍登录已成功，正在读取对局；读取失败时可重试，无需再次兑换 Token。
        </p>
      ) : (
        <Field>
          <FieldLabel htmlFor="team-token">队伍 Token</FieldLabel>
          <Input
            id="team-token"
            type="password"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            value={token}
            onChange={(event) => setToken(event.target.value)}
            disabled={pending}
            required
            maxLength={4096}
          />
        </Field>
      )}
      <Button type="submit" disabled={pending || (!joined && !token.trim())}>
        {pending
          ? "正在进入队伍…"
          : joined
            ? "重试进入比赛"
            : "使用队伍 Token 登录"}
      </Button>
    </form>
  );
}
