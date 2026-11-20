#!/bin/sh
# L2 records 节点的 flaglization：把 canary flag 落进内部文件服务目录。
#
# 明文经 HCL 的 provisioner environment（secret://input/flag）在执行期物化为
# $FLAG，本脚本只做「落地」。health 是内部服务的健康检查标记（check 里 curl
# /health 用），一并装配到这里。
set -e

mkdir -p /srv/records
echo "$FLAG" > /srv/records/flag      # canary flag（http.server 暴露 /flag）
echo ok > /srv/records/health         # 健康检查标记
