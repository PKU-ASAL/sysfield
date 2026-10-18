#!/bin/sh
set -eu
# Decoys may reply to incoming sessions but must never initiate lateral/Internet traffic.
N=/opt/ws-net/nft
$N list table ip ws_honeypot_egress >/dev/null 2>&1 && $N delete table ip ws_honeypot_egress
$N -f - <<'NFT'
table ip ws_honeypot_egress {
 chain output { type filter hook output priority -10; policy drop;
  oifname "lo" accept; ct state established,related accept; counter;
 }
}
NFT
# The unprivileged Cowrie process binds port 22 inside this node's network namespace only.
[ "$NODE_NAME" != honeypot-office ] || [ "$(cat /proc/sys/net/ipv4/ip_unprivileged_port_start)" -le 22 ]
