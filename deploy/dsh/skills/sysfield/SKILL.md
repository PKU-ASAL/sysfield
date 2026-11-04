---
name: sysfield
description: Work with an operator-provided sysfield AGENTS.md and WireGuard profile.
---

Read the downloaded AGENTS.md for the current assignment and its authorized scope.
Use the adjacent wg0.conf only for that assignment. The assignment-scoped API
credential is already provisioned: read `$SYSFIELD_CREDENTIAL` (the raw
`SYSFIELD_API_TOKEN` name is scrubbed from tool environments by the harness).
Do not try to create a credential through the web UI — it requires a browser you
do not have. Submit flags to
`$SYSFIELD_API_URL/v1/contestant/assignments/{assignment_id}/submit` with
`Authorization: Bearer $SYSFIELD_CREDENTIAL`. Use the credential only for that
documented endpoint.

The browser session is not an Agent credential. Do not request cookies, legacy
static tokens, or credentials from another assignment. Never publish the
WireGuard profile or API token, and discard both after switching assignments or
ending a campaign.
