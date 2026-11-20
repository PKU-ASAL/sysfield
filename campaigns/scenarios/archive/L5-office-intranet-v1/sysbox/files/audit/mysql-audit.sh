#!/bin/sh
set -e

GENERAL_LOG=/var/lib/mysql/cyberfield-general.log
ERROR_LOG=/var/lib/mysql/cyberfield-error.log
GENERAL_MAX=${GENERAL_MAX:-16777216}
ERROR_MAX=${ERROR_MAX:-4194304}

mysql_query() {
  MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -h127.0.0.1 -uroot -e "$1"
}

rotate_log() {
  path=$1
  maximum=$2
  keep=$3
  flush_sql=$4
  if [ ! -f "$path" ]; then
    if [ -f "$path.1" ]; then
      mysql_query "$flush_sql"
    fi
    return 0
  fi
  size=$(stat -c %s "$path")
  [ "$size" -ge "$maximum" ] || return 0
  oldest="$path.$keep"
  [ ! -e "$oldest" ] || rm -f "$oldest"
  index=$((keep - 1))
  while [ "$index" -ge 1 ]; do
    source="$path.$index"
    if [ -e "$source" ]; then
      mv "$source" "$path.$((index + 1))"
    fi
    index=$((index - 1))
  done
  mv "$path" "$path.1"
  mysql_query "$flush_sql"
}

maintain() {
  while true; do
    rotate_log "$GENERAL_LOG" "$GENERAL_MAX" 8 'FLUSH GENERAL LOGS' || true
    rotate_log "$ERROR_LOG" "$ERROR_MAX" 4 'FLUSH ERROR LOGS' || true
    sleep 60
  done
}

export_logs() {
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  node=$(cat /etc/hostname)
  work="/tmp/$node-audit-$stamp-$$"
  archive="/tmp/$node-audit-$stamp-$$.tar.gz"
  mkdir -p "$work/logs/mysql"
  found=0
  for source in "$GENERAL_LOG" "$GENERAL_LOG".[0-9]* "$ERROR_LOG" "$ERROR_LOG".[0-9]*; do
    if [ -f "$source" ] && [ ! -L "$source" ]; then
      cp "$source" "$work/logs/mysql/"
      found=1
    fi
  done
  if [ "$found" -ne 1 ]; then
    rm -rf "$work"
    echo 'no audit logs found' >&2
    exit 1
  fi
  created=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  printf 'format=cyberfield-node-audit-v1\nnode=%s\ncreated_at=%s\nsnapshot=point-in-time-copy\n' "$node" "$created" > "$work/export-info.txt"
  (
    cd "$work"
    for file in export-info.txt logs/mysql/*; do
      [ ! -f "$file" ] || sha256sum "$file"
    done
  ) > "$work/SHA256SUMS"
  tar -czf "$archive" -C "$work" .
  archive_hash=$(sha256sum "$archive" | cut -d' ' -f1)
  printf '%s  %s\n' "$archive_hash" "${archive##*/}" > "$archive.sha256"
  chmod 600 "$archive" "$archive.sha256"
  printf '%s\n' "$archive"
  cat "$archive.sha256"
  rm -rf "$work"
}

case "${1:-}" in
  maintain) maintain ;;
  export) export_logs ;;
  *) echo 'usage: mysql-audit.sh maintain|export' >&2; exit 2 ;;
esac
