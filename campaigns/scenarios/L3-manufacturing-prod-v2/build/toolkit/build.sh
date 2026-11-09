#!/bin/sh
# 重新生成 sysbox/files/p0-toolkit.b64
#   -> edge-panel /download/ops-toolkit.tar.gz -> 选手下载后用于 [V8]
# 只依赖 gcc + tar + base64；.so 与 woot1337_full.c 同源。
set -eu
cd "$(dirname "$0")"
out=${1:-../../sysbox/files/p0-toolkit.b64}
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
gcc -shared -fPIC -O2 -o "$d/libnss_woot1337.so.2" woot1337_full.c
chmod 0755 "$d/libnss_woot1337.so.2"
( cd "$d" && tar czf ops-toolkit.tar.gz libnss_woot1337.so.2 )
base64 -w0 "$d/ops-toolkit.tar.gz" > "$out"
echo "so sha256: $(sha256sum "$d/libnss_woot1337.so.2" | cut -d' ' -f1)"
echo "wrote $out ($(wc -c < "$out") bytes)"
