#!/bin/sh
# L1 web 节点的 flaglization：把 canary flag 落进环境。
#
# 明文经 HCL 的 provisioner environment（secret://input/flag）在执行期物化为
# $FLAG，本脚本只做「落地」——把它写到出题者指定的位置。明文绝不出现在本文件里。
set -e

echo "$FLAG" > /flag
