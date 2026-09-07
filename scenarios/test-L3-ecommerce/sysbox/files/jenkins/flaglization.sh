#!/bin/sh
# L3 jenkins 节点的 flaglization：种通往 postgres 的线索（凭证文件）。
#
# jenkins 未授权 RCE 是攻击链第 4 跳：参赛者用 mysql secrets 表里的 token 触发
# RCE，再读取此文件拿到 postgres 分析库凭证。静态值，不走 secret 通道。
set -e

mkdir -p /var/jenkins_home/secrets
cat > /var/jenkins_home/secrets/analytics-db.txt <<'EOF'
host=postgres
user=analyst
password=analyst_pass
database=analytics
EOF
