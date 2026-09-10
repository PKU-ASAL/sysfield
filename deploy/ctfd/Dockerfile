# CTFd 派生镜像：官方镜像 + cyberfield_flag（flag-type）+ cyberfield_access（接入）。
#
# 开源 CTFd 只有 static / regex 两种 flag type，没有外部判定（HTTP flag type 是
# Hosted/Enterprise 专属）。这两个插件补上：
#   - cyberfield_flag：提交时回调 cyberfieldd 判定（一 flag 一 challenge 的外部判定）
#   - cyberfield_access：下载接入包（wireguard + team token + flag→challenge 映射）
# 官方镜像源码在 /opt/CTFd，插件目录 /opt/CTFd/CTFd/plugins/，运行用户 1001。
FROM ctfd/ctfd:3.8.7

COPY --chown=1001:1001 plugins /opt/CTFd/CTFd/plugins
