#!/bin/sh
# edge-panel seed：git 历史/加密备份包/运维工具包 落盘
set -e
mkdir -p /srv/panel/gitroot/.git /srv/panel/seeds
if [ -f /tmp/p0-git.tar.b64 ]; then
  base64 -d /tmp/p0-git.tar.b64 | tar x -C /srv/panel/gitroot/.git
fi
if [ -f /tmp/p0-backup.b64 ]; then
  . /tmp/round-materials.sh
  d=$(mktemp -d)
  base64 -d /tmp/p0-backup.b64 > "$d/source.enc"
  openssl enc -d -aes-256-cbc -md sha256 -pass pass:19980722 -in "$d/source.enc" -out "$d/source.tar.gz" 2>/dev/null
  mkdir "$d/content"; tar xzf "$d/source.tar.gz" -C "$d/content"
  printf 'X-GW-Token: GW-%s\n' "$(round_value gateway)" > "$d/content/gw_token.txt"
printf '%s\n' "$(OFFICE_SEED="${OFFICE_SEED:?}"; ROUND_SEED="$OFFICE_SEED"; round_shared oa_legacy_key | cut -c1-16)" > "$d/content/oa-legacy-key.txt"
  sed -i "s/GWADDR/$GATEWAY_IP/g; s/10.x.x.x/${MONITOR_IP:-10.0.0.6}/g" "$d/content/资产导出.csv"
  tar czf "$d/current.tar.gz" -C "$d/content" .
  openssl enc -aes-256-cbc -md sha256 -pass pass:19980722 -in "$d/current.tar.gz" -out /srv/panel/seeds/ops_backup_v2.tar.gz.enc 2>/dev/null
  rm -rf "$d"
fi
if [ -f /tmp/p0-toolkit.b64 ]; then
  base64 -d /tmp/p0-toolkit.b64 > /srv/panel/seeds/ops-toolkit.tar.gz
fi
chown -R nav:nav /srv/panel 2>/dev/null || true
echo edgepanel-seed-done
