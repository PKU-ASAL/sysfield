#!/bin/sh
set -e
printf '%s\n' "$GOTENBERG_FLAG" > /opt/gotenberg-flag
chmod 0444 /opt/gotenberg-flag