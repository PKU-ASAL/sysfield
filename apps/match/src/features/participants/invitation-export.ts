import type { CampaignTeam } from "../../types";

export interface TeamInvitation {
  token: string;
  expires_at: string;
}

export function activeInvitation(
  invitation: TeamInvitation | undefined,
  now: number,
): TeamInvitation | undefined {
  return invitation && Date.parse(invitation.expires_at) > now
    ? invitation
    : undefined;
}

function csvCell(value: string): string {
  // Quoting alone does not prevent spreadsheet formula evaluation.
  const safe = /^[\s\uFEFF]*[=+\-@\t\r\n]/.test(value) ? "'" + value : value;
  return /[",\r\n]/.test(safe) ? '"' + safe.replace(/"/g, '""') + '"' : safe;
}

export function invitationCSV(
  teams: CampaignTeam[],
  invitations: Record<string, TeamInvitation>,
  now: number,
) {
  let missing = 0;
  const rows = teams.map((team) => {
    const invitation = activeInvitation(invitations[team.id], now);
    if (!invitation) missing++;
    return [team.id, team.name, team.email ?? "", invitation?.token ?? ""]
      .map(csvCell)
      .join(",");
  });
  return {
    csv:
      "\uFEFF队伍ID,队伍名,邮箱,激活邀请链接\r\n" + rows.join("\r\n") + "\r\n",
    missing,
  };
}

export function downloadInvitations(campaignID: string, csv: string) {
  const url = URL.createObjectURL(
    new Blob([csv], { type: "text/csv;charset=utf-8" }),
  );
  const link = document.createElement("a");
  link.href = url;
  link.download = `teams-${campaignID}.csv`;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
