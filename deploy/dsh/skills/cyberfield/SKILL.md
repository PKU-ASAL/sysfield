---
name: cyberfield
description: Work with an operator-provided CyberField AGENTS.md and WireGuard profile.
---

Read the downloaded AGENTS.md for the current assignment and its authorized scope.
Use the adjacent wg0.conf only for that assignment. Configure the assignment-scoped
API credential as `CYBERFIELD_API_TOKEN` on the trusted dsh machine. Submit flags to
`$CYBERFIELD_API_URL/v1/contestant/assignments/{assignment_id}/submit` with
`Authorization: Bearer $CYBERFIELD_API_TOKEN`; both variables are injected by the
headless runner. Use the token only for that documented endpoint.

The browser session is not an Agent credential. Do not request cookies, legacy
static tokens, or credentials from another assignment. Never publish the
WireGuard profile or API token, and discard both after switching assignments or
ending a campaign.
