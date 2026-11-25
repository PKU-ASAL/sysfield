#!/bin/sh
set -e

printf '%s\n' "$FLAG" > /flag
chmod 0444 /flag
