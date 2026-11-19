#!/bin/sh
set -eu
. /tmp/round-materials.sh
token=$(round_value session)
printf "INSERT INTO oa.sessions(token,username,created) VALUES ('%s','ops_liu',NOW()-INTERVAL 30 DAY) ON DUPLICATE KEY UPDATE username=VALUES(username);\n" "$token" >> /tmp/seed-office.sql
sh /tmp/db-wait-seed.sh /tmp/seed-office.sql
rm -f /tmp/seed-office.sql
