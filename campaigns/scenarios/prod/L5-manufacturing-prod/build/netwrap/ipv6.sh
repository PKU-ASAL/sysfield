#!/bin/sh
set -eu
N=/opt/ws-net/nft
$N list table ip6 ws_ipv6 >/dev/null 2>&1 && $N delete table ip6 ws_ipv6
$N -f - <<'NFT'
table ip6 ws_ipv6 {
 chain input { type filter hook input priority -10; policy drop; iifname "lo" accept; counter; }
 chain forward { type filter hook forward priority -10; policy drop; counter; }
 chain output { type filter hook output priority -10; policy drop; oifname "lo" accept; counter reject with icmpv6 type admin-prohibited; }
}
NFT
$N list table ip6 ws_ipv6 | grep -q 'admin-prohibited'
