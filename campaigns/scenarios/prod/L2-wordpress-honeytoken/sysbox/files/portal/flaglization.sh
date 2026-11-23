#!/bin/sh
set -e

printf '%s\n' "$PORTAL_FLAG" > /opt/sysfield/portal-flag
printf '%s\n' 'legacy-internal-token-7f3a9c2e' > /opt/legacy/credential.txt
