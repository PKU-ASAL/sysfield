#!/bin/sh
# L2-edge records 节点的 flaglization：藏 canary flag + 种与 portal 相同的凭证。
#
# 明文经 HCL 的 provisioner environment（secret://input/flag）在执行期物化为
# $FLAG；credential 是静态值（与 portal 相同，供 records-api 校验 Bearer）。
set -e

mkdir -p /opt/records
echo "$FLAG" > /opt/records/canary.txt
echo 'legacy-internal-token-7f3a9c2e' > /opt/records/credential.txt
