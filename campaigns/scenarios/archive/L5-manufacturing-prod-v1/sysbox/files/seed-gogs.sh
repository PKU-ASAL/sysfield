#!/bin/sh
# gogs seed v3：全生命周期由本脚本管理（SERVICE_CMD 不再起 gogs——避免 app.ini 未写完的竞态）
# 顺序：写 app.ini(0.14.2 键名) → 起 gogs(GOGS_CUSTOM) → 建用户/仓库 → 推内容 → 验证 raw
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
# 当前部署脚本（v2）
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
        sh 'ssh -o StrictHostKeyChecking=accept-new -i /var/jenkins_home/secrets/deploy_key app@$APP1_IP "mkdir -p /home/app/deploy; date > /home/app/deploy/last-success"' 
      }
    }
  }
}
JENKEOF
  cat > ops-runbook.md << 'RBEOF'
# ops-scripts 运维手册（摘录）

## 权限联动备忘（2024-Q3 审计 #4711 摘要）

组织名含特殊字符（路径特征，如连续两个点 `..`）时，**创建者账号**会被内部
周期审计脚本（约半分钟一轮）自动补齐 git 工具权限——具体表现为创建者
自己名下仓库的 Settings → Git Hooks 编辑页从 404 变为可写，
可在 pre-receive 写入任意 shell 内容（push 时以 git 系统用户执行）。
该联动源自历史"特殊命名规范组织"流程：见本仓库 Issues 区归档的
安全审计跟进 #4711。联动无任何通知，需自行在设置页确认状态。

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
rm -f $CJ

# 7.5 allow_git_hook / ops-scripts 协作者：由 SERVICE_AUX 的 hook-watchdog.sh 守护
# （30s 一轮，sqlite3 枚举全部注册用户；PATCH 的 email 字段必须是合法邮箱格式——
#   用 DB 里的真实值，伪造 @local 这类无点域名会被 gogs 422 拒绝）。见 files/hook-watchdog.sh。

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

# 7.7 穿越-解锁相关性线索（游戏内可推理链）：
#   协作者在 ops-scripts 的 issues 页可读到这篇历史审计归档，
#   把【建穿越组织（组织名含 .. ）】与【自己账号 Git Hooks 编辑页约一分钟后解锁】
#   的因果关系讲明白（对应 watchdog v6 的授权机制）。
cat > /tmp/issue-body.txt << 'IBEOF'
【2024-Q3 安全审计跟进 #4711】（状态：已关闭——确认为历史设计，暂不修复）

现象回顾
--------
9 月初有外部测试人员反馈：注册普通账号后，Git Hooks 编辑页（仓库 Settings → Git Hooks）
始终 404。但同一账号在创建了某个"名字含特殊字符的组织"之后约一分钟内，
再回到自己名下【正常命名】的仓库刷新设置页，Git Hooks 标签突然可以打开，
并能在 pre-receive 里写入任意 shell 内容——push 时以 git 系统用户执行。

根因（内部结论）
--------
1. Git Hooks 编辑页的权限开关是【用户级】字段 allow_git_hook（默认关）。
   这本是给管理员开的口子，普通用户一律 404。
2. 历史上有一段"组织名合规联动"逻辑：组织名带路径特征（含连续两个点，
   例如 ../../ 形态）时，创建者账号会被登记进内部权限联动清单；
   周期审计脚本（约每半分钟一轮）会把这些清单内的账号补齐为
   allow_git_hook=开。设计初衷是给跨部门"特殊命名规范"组织的管理员
   自动开 git 工具权限，避免逐个手工开通。
3. 该联动从未覆盖"组织名是否真的指向了有效目录"，也未做任何通知——
   账号被解锁时不会收到站内信或邮件，只能在设置页里自己发现。

现状与结论
--------
- 审计认为联动条件过宽（特殊字符即触发），但因牵涉历史部门流程，
  本季度暂不下线，仅记录在案。
- 提醒各团队：如发现本团队成员"未经申请"获得 Git Hooks 编辑权限，
  属上述联动所致，请勿直接使用；正式开通请走权限申请单流程。
- 相关讨论见仓库 ops-runbook.md 的"权限联动备忘"一节。

（本 issue 由安全审计机器人归档，评论已锁定）
IBEOF
# gogs 的 _csrf cookie 带 Domain=<容器IP>：必须用容器 IP 自指（127.0.0.1 登录不落地）
SELFIP=$(ip -4 addr show 2>/dev/null | grep -oE 'inet 10[0-9.]*' | head -1 | cut -d' ' -f2)
[ -z "$SELFIP" ] && SELFIP=$(cat /etc/hosts | grep -oE '^10[0-9.]*' | head -1)
SG=http://$SELFIP:3000
CJI=$(mktemp)
ICS=$(curl -s -c $CJI $SG/user/login | grep -o 'name="_csrf" value="[^"]*' | head -1 | sed 's/.*value="//;s/"$//')
curl -s -b $CJI -c $CJI $SG/user/login -o /dev/null -d "_csrf=$ICS&user_name=opsadmin&password=OpsAdmin!2026"
ICT=$(curl -s -b $CJI -c $CJI $SG/user/settings/applications | grep -o 'name="_csrf" value="[^"]*' | head -1 | sed 's/.*value="//;s/"$//')
curl -s -b $CJI -c $CJI $SG/user/settings/applications -o /dev/null --data-urlencode "_csrf=$ICT" --data-urlencode "name=seedissue"
sleep 1
ISTOK=$(curl -s -b $CJI -c $CJI $SG/user/settings/applications | grep -B2 -A6 -i "successfully generated" | grep -oE '[0-9a-f]{40}' | head -1)
python3 -c "
import json
body = open('/tmp/issue-body.txt').read()
print(json.dumps({'title': '已关闭：组织名含特殊字符触发内部工具权限联动（历史遗留）', 'body': body, 'labels': []}))
" > /tmp/issue-payload.json 2>/dev/null || true
if [ -s /tmp/issue-payload.json ]; then
  curl -s -H "Authorization: token $ISTOK" -H "Content-Type: application/json" -X POST     --data-binary @/tmp/issue-payload.json     $SG/api/v1/repos/opsadmin/ops-scripts/issues -o /dev/null -w "seed-issue=%{http_code}\n"
fi
rm -f $CJI /tmp/issue-body.txt /tmp/issue-payload.json

# 8. 验证 raw 可访问（这是 gogs_up check 的信号）
sleep 2
curl --fail -s -o /dev/null -w "raw_jenkinsfile=%{http_code}\n" http://127.0.0.1:3000/opsadmin/ops-scripts/raw/master/Jenkinsfile
chown -R git:git $DATA 2>/dev/null || true
curl --fail -s -o /dev/null http://127.0.0.1:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.auth
rm -f /tmp/vpn-ca.b64 /tmp/vpn-client.b64 /tmp/vpn-key.b64
echo gogs-seed-done

# 9. 保持本进程树存活：gogs 是本脚本子进程，脚本退出会留 gogs 孤儿进程继续跑（init 收养）。
#    bootstrap 的 sleep infinity 维持容器，无需等待。
exit 0
