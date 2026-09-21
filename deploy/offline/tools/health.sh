#!/bin/sh
set -eu
: "${WEB_URL:=http://127.0.0.1:39888}"
curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$WEB_URL/health"
curl --fail --silent --show-error --retry 20 --retry-all-errors --retry-delay 1 --max-time 5 "$WEB_URL/auth/session"
