#!/bin/sh
# Verify the real TLS listener and trusted server chain, including rejection of anonymous clients.
set -eu
out=$(timeout 5 openssl s_client -ign_eof -connect 127.0.0.1:8443 -CAfile /etc/flagd/ca.crt -verify_return_error -brief </dev/null 2>&1) || true
printf '%s\n' "$out" | grep -q 'Verification: OK'
printf '%s\n' "$out" | grep -Eq 'alert certificate required|alert bad certificate'
echo 'mTLS ready: trusted server, anonymous client correctly rejected'
