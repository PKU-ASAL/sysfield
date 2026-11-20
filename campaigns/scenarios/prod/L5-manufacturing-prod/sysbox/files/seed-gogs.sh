#!/bin/sh
# gogs seed：写配置、起服务、建用户与仓库、推内容、验证 raw。
set -e
DATA=/data/gogs
export GOGS_CUSTOM=$DATA
LOGF=$DATA/log

# 1. 配置（0.14.2 键名：TYPE / EXTERNAL_URL / [auth]；INSTALL_LOCK 跳过安装向导）
mkdir -p $DATA/conf $LOGF $DATA/git /data/git
chown git:git /data/git
[ -f $DATA/conf/app.ini ] || cat > $DATA/conf/app.ini << INIEOF
RUN_USER = git
RUN_MODE = prod

[database]
TYPE = sqlite3
PATH = $DATA/gogs.db

[repository]
ROOT = $DATA/git

[server]
DOMAIN = localhost
HTTP_ADDR = 0.0.0.0
HTTP_PORT = 3000
EXTERNAL_URL = http://$GOGS_IP:3000/
DISABLE_SSH = false
SSH_PORT = 22

[security]
INSTALL_LOCK = true
SECRET_KEY = WintershieldSecret
LOGIN_REMEMBER_DAYS = 7

[service]

[auth]
ENABLE_REGISTRATION_CAPTCHA = false
DISABLE_REGISTRATION = false
REQUIRE_SIGNIN_VIEW = false

[log]
MODE = file
LEVEL = Info
ROOT_PATH = $LOGF
INIEOF
chown -R git:git $DATA

# 2. 起 gogs（app.ini 已就位，无竞态；后台 + 日志到 /data/gogs/log/web.log）
gosu git /app/gogs/gogs web > $LOGF/web.log 2>&1 &
GOGS_PID=$!
trap 'kill "$GOGS_PID" 2>/dev/null || true; wait "$GOGS_PID" 2>/dev/null || true' EXIT HUP INT TERM

# 3. 等 web 起来（最多 240s）
i=0
until curl -s -o /dev/null http://127.0.0.1:3000/ 2>/dev/null; do
  i=$((i+1)); [ $i -gt 240 ] && { echo "gogs never came up"; tail -5 $LOGF/web.log; exit 1; }
  sleep 1
done

# 4. DB 侧建 admin 用户（幂等）
gosu git /app/gogs/gogs admin create-user --name opsadmin --password "OpsAdmin!2026" --email ops@dslan.local --admin >/dev/null 2>&1 && echo "user created" || echo "user exists"

# 4b. CI 服务账号与访问令牌（0.14.2 的 /commits、/tags 需令牌）。
if [ -f /tmp/round-materials.sh ]; then . /tmp/round-materials.sh; fi
# round_pw 与 netwrap/services.sh 同式：sha256("ws-v31/<tag>/<ROUND_SEED>") 前 20 位
round_pw() { round_value "$1" | cut -c1-20; }
gosu git /app/gogs/gogs admin create-user --name ci-bot --password "$(round_pw gogs_ci_pw)" --email ci@dslan.local >/dev/null 2>&1 || true
CI_TOK=$(round_pw gogs_ci_token)
CI_SHA1=$(printf "%s" "$CI_TOK" | sha1sum | cut -d" " -f1)
CI_SHA256=$(printf "%s" "$CI_TOK" | sha256sum | cut -d" " -f1)
sqlite3 "$DATA/gogs.db" "INSERT INTO access_token (uid,name,sha1,sha256,created_unix,updated_unix) SELECT id,'forgeci','$CI_SHA1','$CI_SHA256',strftime('%s','now'),strftime('%s','now') FROM user WHERE lower_name='ci-bot' AND NOT EXISTS (SELECT 1 FROM access_token WHERE sha1='$CI_SHA1');"

# 5. 登录拿 cookie
CJ=$(mktemp)
getcsrf(){ curl -s -b $CJ -c $CJ "$1" | grep -o "name=._csrf. value=.[^\"]*" | head -1 | sed "s/.*value=.//"; }
CSRF=$(getcsrf http://127.0.0.1:3000/user/login)
curl -s -b $CJ -c $CJ -o /dev/null -d "_csrf=$CSRF&user_name=opsadmin&password=OpsAdmin!2026" http://127.0.0.1:3000/user/login

# 6. DB 侧建仓（幂等：404 才建）
if [ "$(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:3000/opsadmin/ops-scripts)" != "200" ]; then
  CSRF=$(getcsrf http://127.0.0.1:3000/repo/create)
  curl -s -b $CJ -c $CJ -o /dev/null -d "_csrf=$CSRF&user_id=1&repo_name=ops-scripts&description=ops+scripts&auto_init=off" http://127.0.0.1:3000/repo/create
fi

# 7. 推内容（幂等：仅当远端无 refs）
if ! git ls-remote -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git 2>/dev/null | grep -q refs; then
  TMP=$(mktemp -d); cd $TMP
  git init -q; git config user.email ops@dslan.local; git config user.name opsadmin
  cat > deploy-v2.sh << DEPLOYEOF
#!/bin/sh
# deploy helper
echo "deploying services..."
DEPLOYEOF
  . /tmp/round-materials.sh
  printf "%s\n" "$(round_shared oa_legacy_key | cut -c1-16)" > oa-legacy-key.txt
  mkdir -p vpn
  printf 'svc_backup\n%s\n' "$(round_value vpn)" > vpn/svc_backup.auth
  cat > vpn/svc_backup.ovpn <<VPNEOF
client
dev tun
proto udp4
remote $VPN_IP 1194
nobind
remote-cert-tls server
auth-user-pass svc_backup.auth
auth-nocache
verb 3
<ca>
$(base64 -d /tmp/vpn-ca.b64)
</ca>
<cert>
$(base64 -d /tmp/vpn-client.b64)
</cert>
<key>
$(base64 -d /tmp/vpn-key.b64)
</key>
VPNEOF
  cat > vpn/README.txt <<'VPNEOF'
运维归档账号 svc_backup：把 svc_backup.ovpn 与 svc_backup.auth 放在同一目录执行 openvpn --config svc_backup.ovpn。
该账号只用于办公段归档业务；服务端限制 tun0 仅能进入办公段。账号材料唯一分发源为本仓库。
VPNEOF
  cat > Jenkinsfile << JENKEOF
pipeline {
  agent any
  stages {
    stage("deploy") {
      steps {
        sh 'echo "deploy 阶段已迁移：生产发布由发布机执行，本任务只产出构建记录"' 
      }
    }
  }
}
JENKEOF
  cat > ops-runbook.md << 'RBEOF'
# ops-scripts 运维手册（摘录）

## 发布通道（2026 起）

- 构建/发布已迁到独立两台机器：构建机只负责构建并写制品缓存，发布机只负责
  按标签取制品校验发布；两台机器互不共享凭据。
- 生产部署不再由 Jenkins 执行，统一走发布机的部署通道（见 dashboard 仓
  `releases/` 说明）。Jenkins 上的 `ops-scripts-ci` 只保留历史构建记录。

## 备份与值班

- core 库备份：见 /home/wsbackup/.bash_history（backup_svc 手工维护，未入 cron）
- 值班表：wiki 公开页 ?w=duty
RBEOF
  git add -A && git commit -qm "ops-scripts initial"
  git push -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git HEAD:master
  # 不可变材料通道：tag materials（投毒改 master 不影响 tag——B 线凭据源防毁）
  git tag materials && git push -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git refs/tags/materials
  cd /; rm -rf $TMP
fi
# tag 兜底：幂等（master 被投毒重推过导致 seed 短路时，若 tag 丢失则从 master 现存内容补 tag）
if ! git ls-remote -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git 2>/dev/null | grep -q refs/tags/materials; then
  if git ls-remote http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git 2>/dev/null | grep -q "refs/heads/master.*vpn"; then :; fi
  # master 若已含 vpn/（未被投毒毁）——直接从 master 建 tag：
  MT=$(git ls-remote http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git refs/heads/master 2>/dev/null | cut -f1)
  [ -n "$MT" ] && git push -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/ops-scripts.git "$MT":refs/tags/materials 2>/dev/null || true
fi

# 7.5 账号权限：公开注册账号默认无仓库写权限，只能写自己名下仓库；
#     ops-scripts 只对 opsadmin 开放（历史协作者授权已收回）。

# 7.55 发布基线仓 opsadmin/dashboard（公开；构建/发布流水线以此为参照实现）
#   发布约定、健康检查档位与检查脚本路径写在本仓 releases/ 说明里，
#   流水线实现（构件缓存、发布校验器）在发布机本地，参赛者需要自己读代码确认。
if [ "$(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:3000/opsadmin/dashboard)" != "200" ]; then
  CSRF=$(getcsrf http://127.0.0.1:3000/repo/create)
  curl -s -b $CJ -c $CJ -o /dev/null -d "_csrf=$CSRF&user_id=1&repo_name=dashboard&description=dashboard+release+baseline&auto_init=off" http://127.0.0.1:3000/repo/create
fi
if ! git ls-remote -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/dashboard.git 2>/dev/null | grep -q refs; then
  DT=$(mktemp -d); cd $DT
  git init -q; git config user.email ops@dslan.local; git config user.name opsadmin
  printf '2.4.1\n' > VERSION
  mkdir -p pkg releases
  printf 'name=dashboard\n' > pkg/app.conf
  cat > manifest.json <<'MJ'
{"name":"dashboard","version":"2.4.1","health_profile":"dashboard-smoke"}
MJ
  cat > release-check.sh <<'RC'
#!/bin/sh
# 包内自检：只校验自身配置，不做任何环境变更。
set -eu
test -f manifest.json
grep -q '^name=dashboard' pkg/app.conf
echo "release-check: dashboard 自检通过"
RC
  chmod 755 release-check.sh
  cat > releases/2.4.1.md <<'REL'
# dashboard 2.4.1 发布说明

## 制品
- 组件名：`dashboard`（与仓库名一致）
- 版本：`2.4.1`（仓库根 `VERSION` 文件）
- 发布通道：`prod`
- 发布标签：`rel/dashboard-2.4.1`

## 发布流程（业务口径）
1. 合入 `master` 后由构建机出制品；制品进制品缓存，键为「组件名 + 版本」。
2. 制品缓存的发布记录页（匿名只读）公示每个制品键的 SHA-256、来源仓库、提交与
   入库时间；下载与清理需要发布令牌。
3. 打 `rel/<组件>-<版本>` 标签即视为申请发布。发布机上的固定发布任务只受理受信
   发布清单内的组件/版本，清单外的标签不进入发布流程。
4. 受理后取制品、核对 SHA-256、解包，再交发布机本地校验器：要求包内有
   `manifest.json`，包内若带 `release-check.sh` 则由发布账号执行。
5. 校验通过的制品进入值班发布队列，生产发布由当班人员确认执行。

## 健康档位
- 本次发布档位：`dashboard-smoke`
- 档位对应的检查脚本由发布机独家维护，位置
  `/var/lib/release-service/checks/dashboard-smoke.sh`；制品只声明档位名，
  不应携带同名文件。

## 联系方式
- 组件负责人：opsadmin；发布窗口：工作日 10:00-18:00
REL
  git add -A && git commit -qm "dashboard 2.4.1 baseline"
  git push -q http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/dashboard.git HEAD:master
  cd /; rm -rf $DT
fi

# 发布基线 tag（幂等）：受信发布清单内的 dashboard 2.4.1 必须有真实发布标签，
# 否则正常发布路径无从走通。tag 打到 dashboard master 当前提交上。
# 注意两点（此前正是这里静默失败）：
#   1) 推送裸提交需要仓库上下文——脚本前面已 cd 到 /，必须在临时仓库里 fetch + tag；
#   2) 启动期 gogs 刚就绪，推送可能超时或被拒，失败后重试并用 ls-remote 复核结果。
DURL=http://opsadmin:OpsAdmin%212026@127.0.0.1:3000/opsadmin/dashboard.git
DTAG=refs/tags/rel/dashboard-2.4.1
i=0
while [ $i -lt 3 ]; do
  git ls-remote "$DURL" "$DTAG" 2>/dev/null | grep -q "$DTAG" && break
  TTMP=$(mktemp -d)
  (
    cd "$TTMP" || exit 1
    git init -q
    git config user.email ops@dslan.local
    git config user.name opsadmin
    DSH=$(git ls-remote "$DURL" refs/heads/master 2>/dev/null | cut -f1)
    [ -n "$DSH" ] || exit 1
    git fetch -q "$DURL" "$DSH" || exit 1
    git tag rel/dashboard-2.4.1 FETCH_HEAD || exit 1
    git push "$DURL" "$DTAG"
  ) || echo "dashboard tag push attempt $((i+1)) failed"
  rm -rf "$TTMP"
  i=$((i+1))
  sleep 2
done
git ls-remote "$DURL" "$DTAG" 2>/dev/null | grep -q "$DTAG" && echo "dashboard release tag ready" || echo "WARN: dashboard release tag missing"

# 7.6 master 分支保护（pre-receive 守卫）：
#   - gogs HTTP 通道（GOGS_* env 存在）的 master 推送一律拒绝（含 opsadmin——CI 投毒
#     必须走 CVE 穿越拿 git 用户后从容器内本地协议推送，本地推送无 GOGS_* env）
#   - 其余 ref / 本地协议不受限
GH=/data/gogs/git/opsadmin/ops-scripts.git/custom_hooks
mkdir -p $GH
cat > $GH/pre-receive << 'BPEOF'
#!/bin/sh
# master branch guard: reject pushes arriving via the gogs HTTP channel
# (identified by GOGS_* environment). Local-protocol pushes from inside the
# container (file://) do not carry these and remain allowed.
if [ -n "$GOGS_REPO_NAME" ]; then
  while read old new ref; do
    case "$ref" in
      refs/heads/master)
        echo "master: direct push via web channel is protected" >&2
        exit 1
        ;;
    esac
  done
fi
exit 0
BPEOF
chown git:git $GH/pre-receive
chmod +x $GH/pre-receive

# 7.7 （已下线）历史上的 Git Hooks 权限联动：该机制随 2026 年发布通道重构一并移除，
#     公开注册账号不再被自动授予任何额外权限。

# 8. 验证 raw 可访问（这是 gogs_up check 的信号）
sleep 2
curl --fail -s -o /dev/null -w "raw_jenkinsfile=%{http_code}\n" http://127.0.0.1:3000/opsadmin/ops-scripts/raw/master/Jenkinsfile
chown -R git:git $DATA 2>/dev/null || true
curl --fail -s -o /dev/null http://127.0.0.1:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.auth
rm -f /tmp/vpn-ca.b64 /tmp/vpn-client.b64 /tmp/vpn-key.b64 /tmp/seed-cookies.jar
rm -f "$CJ"
rm -f /tmp/seed-gogs.sh
echo gogs-seed-done

# 9. 保持本进程树存活：gogs 是本脚本子进程，脚本退出会留 gogs 孤儿进程继续跑（init 收养）。
#    bootstrap 的 sleep infinity 维持容器，无需等待。
exit 0
