#!/bin/sh
set -eu
. /tmp/round-materials.sh
token="dt_$(round_value data)"
printf "DELETE FROM core_prod.secret_vault; INSERT INTO core_prod.secret_vault(vault_data) VALUES ('%s');\n" "$token" >> /tmp/seed-dbcore.sql
sh /tmp/db-wait-seed.sh /tmp/seed-dbcore.sql
rm -f /tmp/seed-dbcore.sql
