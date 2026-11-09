# 制造业 v2 镜像构建源码

此目录保存 Dockerfile、应用源码、构建/验证工具、静态资源以及镜像发布清单。
这次入库只整理源文件；不构建、推送镜像，不修改赛题 HCL、既有镜像 digest 或运行实例。
`images.json` 是已发布镜像引用，`images.source.json` 是显式源码构建入口，
`release.json` 保留发布记录；它们不是临时缓存或互斥锁文件。

## 未入库的本地输入

原文件保留在服务器本地及受限备份中，不应 `git add -f`：

- `common/hardened`：由 `common/hardened.c` 编译的 Linux/amd64 ELF。
- `backup/sudo-1.9.16p2.tar.gz`：独立管理的第三方下载归档，不是本项目手写源码。
- `netwrap/deploy_key` 与 `.pub`：同一套实验环境 SSH 密钥对。
- `flagd/certs/`：服务私钥及与实验客户端材料配对的 CA/服务证书。
- `tengine/gw-token`：本机网关令牌；Nginx 配置只提交 `__GATEWAY_TOKEN__` 模板。
- `.prepare.lock`、Java `.class`、Python 缓存及其他编译/缓存文件。

`build-all.sh` 会先检查必要输入是否齐全，缺失时在调用镜像准备工具之前退出，
不会自动创建凭据、下载文件或用不匹配的材料代替现有输入。不要对正在比赛的服务器运行构建脚本。

## 后续隔离构建

仅在比赛结束、获准进行隔离构建后，在独立 Linux/amd64 构建环境中：

1. 从本源码编译静态 Linux 包装程序，例如在赛题目录执行
   `cc -O2 -static -s -o build/common/hardened build/common/hardened.c`。
2. 从可信来源准备 sudo 源码归档并校验；本次服务器已有归档的 SHA-256 为
   `976aa56d3e3b2a75593307864288addb748c9c136e25d95a9cc699aafa77239c`。这是现有文件的内容校验记录，不代替上游签名验证。
3. 从受限构建材料存储提供配对的 SSH 密钥及证书。若另建实验密钥/CA，必须同步验证
   SSH 认证双方、mTLS 客户端材料和依赖这些材料的赛题种子；不能将新证书与旧客户端混用。
   `flagd/gen-certs.sh` 会写 `/etc/flagd`，只能在隔离容器里使用，不要在宿主机直接执行。
4. 提供仅由字母、数字、下划线或连字符构成的本地网关令牌。Tengine 镜像构建时把它填入模板；
   实例启动时仍由既有 `seed-tengine.sh` 替换为每轮派生令牌。
5. 审核 `images.source.json` 后再显式执行 `sh build/build-all.sh`。
   构建工具可能重生成赛题材料；输出镜像不会自动变成现有的 registry digest。
   镜像构建、发布、赛题材料更新与真实运行验收是独立操作，不属于本次 Git 入库。

`tools/release-runtime.py` 等工具可调用 Docker/网络，不能当成无副作用的静态检查运行。
源码布局检查可用 `python3 build/tools/test-source-layout.py`，不连接 Docker 或线上服务。
