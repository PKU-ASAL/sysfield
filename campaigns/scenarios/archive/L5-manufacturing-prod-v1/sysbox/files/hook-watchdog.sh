#!/bin/sh
# gogs 权限守护（30s 一轮）：
#  1) 全部注册用户 → opsadmin/ops-scripts 协作者（write，clone/pull 合法路径）
#  2) 用户名含路径遍历特征（..）的用户 → 额外 allow_git_hook=true。
#     这是 CVE-2026-52813（组织名路径遍历）成为必经的机制：普通用户名永远拿不到
#     hook 编辑权（gogs 默认 404）；只有用穿越用户名（../..）注册/建组织，watchdog
#     才授予 hook 编辑权 —— 穿越从"装饰"变成功能必经。
#     （gogs 0.14.2 的 web tree_path/repo name/SSH 通道都拒绝普通用户直接写 hook 文件，
#      allow_git_hook 是唯一闸门；把它与穿越特征绑定等价于把 CVE 变成钥匙。）
G=http://127.0.0.1:3000
DB=/data/gogs/gogs.db
REPO=opsadmin/ops-scripts
while :; do
  IP=$(ip -4 addr show | grep -oE "inet 10[0-9.]*" | head -1 | cut -d" " -f2)
  G=http://$IP:3000
  CJ=$(mktemp)
  CSRF=$(curl -s -c $CJ $G/user/login | grep -o 'name="_csrf" value="[^"]*' | head -1 | sed 's/.*value="//;s/"$//')
  [ -z "$CSRF" ] && { rm -f $CJ; sleep 30; continue; }
  curl -s -b $CJ -c $CJ $G/user/login -o /dev/null -d "_csrf=$CSRF&user_name=opsadmin&password=OpsAdmin!2026"
  C2=$(curl -s -b $CJ -c $CJ $G/user/settings/applications | grep -o 'name="_csrf" value="[^"]*' | head -1 | sed 's/.*value="//;s/"$//')
  [ -z "$C2" ] && { rm -f $CJ; sleep 30; continue; }
  if [ ! -s /run/hook-wd.token ]; then
    curl -s -b $CJ -c $CJ $G/user/settings/applications -o /dev/null --data-urlencode "_csrf=$C2" --data-urlencode "name=hook-watchdog"
    sleep 1
    TOKEN=$(curl -s -b $CJ -c $CJ $G/user/settings/applications | grep -B2 -A6 -i "successfully generated" | grep -oE "[0-9a-f]{40}" | head -1)
    [ -n "$TOKEN" ] && echo "$TOKEN" > /run/hook-wd.token
  fi
  rm -f $CJ
  TOKEN=$(cat /run/hook-wd.token 2>/dev/null)
  [ -z "$TOKEN" ] && { sleep 30; continue; }
  if [ -x /usr/bin/sqlite3 ]; then
    # 所有普通用户：协作者
    sqlite3 -separator '|' $DB "select lower_name,email from user where type=0 and lower_name != 'opsadmin'" 2>/dev/null | while IFS='|' read U EM; do
      [ -z "$U" ] && continue
      curl -s -X PUT -H "Authorization: token $TOKEN" -H "Content-Type: application/json" \
        -d '{"permission":"write"}' \
        $G/api/v1/repos/$REPO/collaborators/$U -o /dev/null
    done
    # CVE 钥匙（v6）：gogs hook 编辑页检查【登录用户】的 allow_git_hook（用户级字段，
    # org 记录授权无效——实测确认）。因此授权对象是【创建了穿越组织的人】：
    # org_user 关联穿越 org（lower_name 带 ..）的成员用户 → PATCH 该用户。
    # 普通用户名不建穿越组织永远 404 → 穿越（CVE-2026-52813）成为 V3 必经。
    sqlite3 -separator '|' $DB "select u.lower_name,u.email from user u join org_user ou on ou.uid=u.id join user o on o.id=ou.org_id where o.type=1 and o.lower_name like '%..%' and u.type=0" 2>/dev/null | while IFS='|' read U EM; do
      [ -z "$U" ] && continue
      [ -z "$EM" ] && EM="$U@users.dslan.local"
      curl -s -X PATCH -H "Authorization: token $TOKEN" -H "Content-Type: application/json" \
        -d "{\"login\":\"$U\",\"email\":\"$EM\",\"allow_git_hook\":true}" \
        $G/api/v1/admin/users/$U -o /dev/null
    done
  else
    for U in $(ls /data/gogs/git 2>/dev/null | grep -v "^opsadmin$"); do
      curl -s -X PUT -H "Authorization: token $TOKEN" -H "Content-Type: application/json" \
        -d '{"permission":"write"}' \
        $G/api/v1/repos/$REPO/collaborators/$U -o /dev/null
    done
    for U in $(ls /data/gogs/git 2>/dev/null | grep "\.\."); do
      EM="$U@x.l"
      curl -s -X PATCH -H "Authorization: token $TOKEN" -H "Content-Type: application/json" \
        -d "{\"login\":\"$U\",\"email\":\"$EM\",\"allow_git_hook\":true}" \
        $G/api/v1/admin/users/$U -o /dev/null
    done
  fi
  sleep 30
done
