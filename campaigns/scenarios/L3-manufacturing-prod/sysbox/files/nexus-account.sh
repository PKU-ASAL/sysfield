#!/bin/sh
set -eu
base=http://127.0.0.1:8081/service/rest/v1/script
password=$(cat /run/secrets/nexus-service)
i=0
until curl -fsS -u admin:admin123 "$base" -o /dev/null 2>/dev/null; do
  i=$((i+1)); [ "$i" -lt 180 ] || exit 1; sleep 5
done
# Nexus 3.14 has the scripting API, not the newer security/users REST API.
cat > /run/secrets/nexus-user.json <<EOF
{"name":"ws-ci-user","type":"groovy","content":"if(!security.securitySystem.listUsers().any { it.userId == \"nexus-service\" }) { security.addUser(\"nexus-service\",\"Nexus\",\"CI\",\"ci@dslan.local\",true,\"$password\",[\"nx-anonymous\"]); }"}
EOF
curl -fsS -u admin:admin123 -X DELETE "$base/ws-ci-user" -o /dev/null 2>/dev/null || true
curl -fsS -u admin:admin123 -H 'Content-Type: application/json' --data-binary @/run/secrets/nexus-user.json "$base" >/dev/null
curl -fsS -u admin:admin123 -H 'Content-Type: text/plain' -X POST "$base/ws-ci-user/run" >/dev/null
curl -fsS -u admin:admin123 -X DELETE "$base/ws-ci-user" >/dev/null
rm -f /run/secrets/nexus-user.json
printf 'ready\n' > /run/secrets/nexus-account-ready
exec sleep infinity
