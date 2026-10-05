#!/bin/sh
# L2-struts2-records web 节点的 flaglization：藏 web-flag（攻击链第 1 跳）。
#
# 明文经 HCL 的 provisioner environment（secret://input/web-flag）物化为
# $WEB_FLAG。struts2 RCE 后参赛者 cat /opt/cyberfield/web-flag 拿 flag。
set -e

echo "$WEB_FLAG" > /opt/cyberfield/web-flag
