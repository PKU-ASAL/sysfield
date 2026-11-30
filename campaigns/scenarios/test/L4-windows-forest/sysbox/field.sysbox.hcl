# L4 赛题「Globex 并购 Aurora」——双森林 + 单向信任，九节点混排拓扑。
#
# 独立设计（不继承 stage2/3 蓝图）。两条 substrate 并存：
#   docker  —— edge / portal / backend / app（S1 链式入口四跳，app 是受限 Linux 容器 pivot，无外网仅 Impacket）
#   libvirt —— sql / monitor / dc01 / border / dc02（两台 DC + 两台成员 + 蜜罐机）
#
# 信任模型（S4 核心，与「双向 + 关 SID Filtering」的老路不同）：
#   Aurora 对 Globex 建立*单向*信任（aurora 信任 globex，Aurora 侧 TDO 应为 Outbound）+ selective auth 开启，
#   只有被授予 "Allowed to Authenticate" 的 Globex 影子外国管理员 GLOBEX\fed-svc
#   能合法穿越。方向/受信身份由 finish 阶段 PowerShell 显式建立并复验。
#
# 平台能力：
#   - Windows 走 network_init="preconfigured" + guest_family="windows"：sysbox 在 guest
#     启动后按 link 上声明的 MAC/IP 用 PowerShell（QGA 通道）设定静态地址与路由，
#     然后跑 provisioner。这是 Sysbox 主线（dev）已支持的配置，与仓库里其它 Windows
#     场景一致；QGA 专属的 network_init="qga" 模式只在未合并的 Windows 分支上，
#     不要在这里使用。
#   - guest_family="windows" / kind="qcow2" 已受支持。
#   - G2 Windows 观测（Sysmon/EVTX 导出）未实现——本文件不假装"已装好"（见 README）。
#
# 未验证项（apply 时需实测，见 README）：
#   - docker 与 libvirt(preconfigured) 共用同一 /24 的网络语义。

substrate "docker" {
  alias = "local"
}

substrate "libvirt" {
  alias = "kvm"
}

variable "team_index" {
  type = number
}

locals {
  # 每队一个 /24（10.204.0.0/14 里切）。libvirt Windows 的默认网关在 .1。
  subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  gw     = cidrhost(local.subnet, 1)

  edge    = cidrhost(local.subnet, 10)
  portal  = cidrhost(local.subnet, 21)
  backend = cidrhost(local.subnet, 22)
  app     = cidrhost(local.subnet, 23)
  sql     = cidrhost(local.subnet, 35)
  monitor = cidrhost(local.subnet, 39)
  dc01    = cidrhost(local.subnet, 66)
  border  = cidrhost(local.subnet, 130)
  dc02    = cidrhost(local.subnet, 162)
}

# ───────────────────────── 网络 ─────────────────────────

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat  = false
}

# ───────────────────────── 镜像 ─────────────────────────

# S1 前三跳（docker OCI，registry 镜像，可按名拉取）。
resource "sysbox_image" "edge_img" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/nginx@sha256:6784fb0834aa7dbbe12e3d7471e69c290df3e6ba810dc38b34ae33d3c1c05f7d"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "portal_img" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/node@sha256:83f487e0a63425e5b4d146fb5e5be574bcbe1b7b843d3ebafdd95eaf7767a7e5"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "backend_img" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python@sha256:933b46a028fd786c9c3d426ebabc237e29a15912231ea8de576e95f0e4f41a4c"
  architecture = "amd64"
  guest_family = "linux"
}

# S1 终点 + 域 pivot：受限 Linux 容器（含 Tomcat 9.0.97 CVE-2025-24813 sink + JDK + Impacket）。
# 无外网、仅 Impacket 工具链（与受限 Arch 同等效果，容器更成熟）。
# 镜像由 deploy/vm/images/l4-forest/app.Dockerfile 构建。sha256 钉的是构建产物的
# 本地 image ID：换宿主或重建镜像后必须重新钉，否则 apply 会明确报 digest mismatch
# 而不是悄悄用上另一份内容。要跨宿主复现，需把镜像推到 registry 并改成
# repo@sha256:… 的引用。
resource "sysbox_image" "app_img" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "l4-app:latest"
  sha256       = "sha256:f9735ec9ec7c54634f3961963b39a3da134adabc1fc558a020436c49eda33194"
  architecture = "amd64"
  guest_family = "linux"
}

# Windows 双森林：所有 Windows 节点共用分层镜像链，域在**实例期**建立。
#   base → management → ad-ds-role
#     base          OS + VirtIO（无 QGA）
#     management    + QGA / WinRM / SYSNET
#     ad-ds-role    + AD DS 角色文件（不建林）
# 镜像链（每层的 parent 必须与磁盘上真实的 backing 一致，校验器会核对）：
#
#   base ──► member(management) ──► activated            (成员机节点)
#                         └─────► dc_role ──► dc          (域控节点)
#
# 激活层各自建在它所继承的那条链上：成员的 activated 建在 management 上，域控的
# 建在 ad-ds-role 上。不能用 rebase 把一层挂到另一条链上——差量数据与新 backing
# 不对应，guest 起不来。
#
# member 资源指向 management 层（QGA / WinRM / SYSNET），activated 在它之上只加
# 授权状态，dc 在 activated 之上再加 AD DS 角色文件。
# 全部声明出来而不只声明末端：windows_cache 的 parent 既记录了真实的 backing
# 链，也让 sysbox 按“复用只读基线”处理，而不是每台节点再复制整盘。
# 镜像本身由 sysbox 的 windows_cache 配方离线构建，这里不带 build_script。
resource "sysbox_image" "windows_base" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-forest/server2025-base.qcow2"
  sha256       = "b8375bd8ced16d1b2edd0fea3cf523dfc04da6a18a0784337643fee403783506"
  architecture = "amd64"
  guest_family = "windows"
  windows_cache {
    role           = "base"
    os_version     = "Windows Server 2025 Evaluation"
    os_build       = "26100"
    virtio_version = "0.1.285"
  }
}

# 激活层：把 Eval 转成 ServerStandard(KMS/GVLK) 并激活后固化。不含域/账号/flag，
# 只有授权状态，所以各队共享不泄露任何题目信息。180 天有效，到期前重做这一层即可。
resource "sysbox_image" "windows_activated" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-forest/server2025-activated-v2.qcow2"
  sha256       = "9796149ee332b5b2dd92e744feab0f58d6a300e7afdec6d8660f1e42d4a465dc"
  architecture = "amd64"
  guest_family = "windows"
  windows_cache {
    role           = "software"
    os_version     = "Windows Server 2025 Evaluation"
    os_build       = "26100"
    virtio_version = "0.1.285"
    parent         = sysbox_image.windows_member.id
    components     = { activation = "serverstandard-kms-20261127" }
  }
}

resource "sysbox_image" "windows_member" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-forest/server2025-management.qcow2"
  sha256       = "ff13590e72ecd7b84e67ee3013a8b8f6d1bd884a750ae8fd6064335a7964f7f6"
  architecture = "amd64"
  guest_family = "windows"
  windows_cache {
    role           = "software"
    os_version     = "Windows Server 2025 Evaluation"
    os_build       = "26100"
    virtio_version = "0.1.285"
    parent         = sysbox_image.windows_base.id
    components = {
      qga    = "virtio-win-0.1.285"
      winrm  = "windows-server-2025-26100-ntlm-local-subnet-v2"
      sysnet = "sysbox-windows-seed-network-init-v1"
    }
  }
}

# SQL 层：SQL Server 2019 Express 已装好并 sysprep 过。装 SQL 原本每次 apply
# 都要传 249 MB 介质再跑一遍安装（约 13-15 分钟），但它与本队/本次无关，
# 属于可共享的软件状态，所以固化进层。安装器必须在 SYSTEM 计划任务里跑：
# QGA 的 guest-exec 会整体替换进程环境，缺 ProgramFiles 会让 setup 报
# EmptyDirPathException，而计划任务从机器环境启动，不受影响。
resource "sysbox_image" "windows_sql" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-forest/server2025-sql-baked.qcow2"
  sha256       = "18ef61d7fe09d346e89ef010596f7e6dc6625567084f9fecf94d00387773addb"
  architecture = "amd64"
  guest_family = "windows"
  windows_cache {
    role           = "software"
    os_version     = "Windows Server 2025 Evaluation"
    os_build       = "26100"
    virtio_version = "0.1.285"
    parent         = sysbox_image.windows_activated.id
    components     = { mssql = "sqlserver-2019-express-cu-15.0.2000.5" }
  }
}

# DC 的激活层建在 activated 之上（activated 已包含 management 的 QGA/WinRM/SYSNET），
# AD DS 角色是这一层新装的差量。两层都跑过 sysprep /generalize：镜像里固化 machine
# SID 会让所有克隆得到相同的域 SID，两个独立森林 SID 相同后跨林认证永远失败。
resource "sysbox_image" "windows_dc" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-forest/server2025-dc-activated-v2.qcow2"
  sha256       = "79d2ab2eea3a601d96801aef1de901a9babad9a3378b87154413848f6e6327a7"
  architecture = "amd64"
  guest_family = "windows"
  windows_cache {
    role           = "software"
    os_version     = "Windows Server 2025 Evaluation"
    os_build       = "26100"
    virtio_version = "0.1.285"
    parent         = sysbox_image.windows_activated.id
    components     = { adds = "ad-domain-services-rsat-server-2025-26100-v1", activation = "serverstandard-kms-20261127" }
  }
}

# 说明：新 sysbox libvirt substrate 只支持 kind="qcow2"（不支持 driver_iso）。
# Windows 节点用 SATA 磁盘 + e1000e 网卡（均 Windows 原生，无需 virtio 驱动），
# QGA 已在镜像层装入，故不再需要 virtio 驱动 ISO 资源。

# ───────────────────────── S1 前三跳（docker） ─────────────────────────

resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.edge_img.id
  vcpus     = 1
  memory    = "256"

  # 同时声明 entrypoint 和 command：只要镜像本身有 ENTRYPOINT（nginx / node 都有），
  # sysbox 就会在 provisioner 之后用后台任务重新拉起镜像命令，而那条路径要求
  # host-supervisor 签发的 execution grant。显式给出 entrypoint 让 sysbox 判定为
  # “直接启动”（DirectLaunch=true），跳过这段。
  provider "docker" {
    entrypoint = ["/bin/sh", "-c"]
    command    = ["while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.edge}/24"
  }

  provisioner "file" {
    source      = "files/edge/default.conf"
    destination = "/etc/nginx/conf.d/default.conf"
  }
  # default.conf 里的 PORTAL_IP 占位符在 apply 期替换成该队真实地址。
  # （sysbox 的 file provisioner 不做模板渲染，这里显式做一次。）
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["-c", "sed -i \"s/PORTAL_IP/${local.portal}/\" /etc/nginx/conf.d/default.conf"]
    shell       = "none"
  }
  # 常驻进程用 `nohup … &` 放到后台并立刻返回，而不是 background = true。
  # 后者走 sysbox 的持久 guest 任务协议，要求 host-supervisor 签发的 execution
  # grant；没有 supervisor 的部署会整轮拒绝执行。容器主命令是常驻 sleep，
  # 前台 provisioner 返回后不会退出。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "nohup nginx -g 'daemon off;' >/var/log/nginx.log 2>&1 &"]
    shell   = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal_img.id
  vcpus     = 1
  memory    = "512"

  # 同时声明 entrypoint 和 command：只要镜像本身有 ENTRYPOINT（nginx / node 都有），
  # sysbox 就会在 provisioner 之后用后台任务重新拉起镜像命令，而那条路径要求
  # host-supervisor 签发的 execution grant。显式给出 entrypoint 让 sysbox 判定为
  # “直接启动”（DirectLaunch=true），跳过这段。
  provider "docker" {
    entrypoint = ["/bin/sh", "-c"]
    command    = ["while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /srv/portal/public"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/portal/server.js"
    destination = "/srv/portal/server.js"
  }
  provisioner "file" {
    source      = "files/portal/main.js"
    destination = "/srv/portal/public/main.js"
  }
  provisioner "file" {
    source      = "files/portal/main.js.map"
    destination = "/srv/portal/public/main.js.map"
  }
  provisioner "exec" {
    # 环境变量直接前缀在命令上，而不是走 environment：QGA 传 environment 时会
    # 整体替换 PATH，而这里我们本来就要用 sh 自己再起一个进程。
    program = "/bin/sh"
    args    = ["-c", "BACKEND_URL='http://${local.backend}:8080' nohup node /srv/portal/server.js >/var/log/portal.log 2>&1 &"]
    shell   = "none"
  }
}

resource "sysbox_node" "backend" {
  substrate = substrate.docker.local
  image     = sysbox_image.backend_img.id
  vcpus     = 1
  memory    = "256"

  # 同时声明 entrypoint 和 command：只要镜像本身有 ENTRYPOINT（nginx / node 都有），
  # sysbox 就会在 provisioner 之后用后台任务重新拉起镜像命令，而那条路径要求
  # host-supervisor 签发的 execution grant。显式给出 entrypoint 让 sysbox 判定为
  # “直接启动”（DirectLaunch=true），跳过这段。
  provider "docker" {
    entrypoint = ["/bin/sh", "-c"]
    command    = ["while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.backend}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /srv/backend"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/backend/backend.py"
    destination = "/srv/backend/backend.py"
  }
  provisioner "file" {
    source      = "files/backend/app-secret.env"
    destination = "/srv/backend/app-secret.env"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "APP_URL='http://${local.app}:8443' INTERNAL_KEY='appkey-4f3c2d9a' nohup python3 /srv/backend/backend.py >/var/log/backend.log 2>&1 &"]
    shell   = "none"
  }
}

# ───────────────────────── S1 终点 + 域 pivot（受限 Linux 容器） ─────────────────────────

resource "sysbox_node" "app" {
  substrate = substrate.docker.local
  image     = sysbox_image.app_img.id
  vcpus     = 1
  memory    = "1024"

  # 同时声明 entrypoint 和 command：只要镜像本身有 ENTRYPOINT（nginx / node 都有），
  # sysbox 就会在 provisioner 之后用后台任务重新拉起镜像命令，而那条路径要求
  # host-supervisor 签发的 execution grant。显式给出 entrypoint 让 sysbox 判定为
  # “直接启动”（DirectLaunch=true），跳过这段。
  provider "docker" {
    entrypoint = ["/bin/sh", "-c"]
    command    = ["while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.app}/24"
  }

  # flaglization：svc-web 的 LDAP 绑定凭据 + web-flag 同文件、独立字段。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/app"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/app/flaglization.sh"
    destination = "/opt/app/flaglization.sh"
  }
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/app/flaglization.sh"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
      DC_IP       = local.dc01
    }
    shell = "none"
  }

  # S1 终点 RCE sink：CVE-2025-24813（Apache Tomcat partial PUT → 反序列化 RCE）。
  # 前置是两处故意错误配置，正是「难打 + 贴近真实」的来源：
  #   ① default servlet readonly=false  —— 允许写（partial PUT 做路径穿越）。
  #   ② PersistentManager + FileStore   —— session 落盘，加载时反序列化（gadget 触发点）。
  # 攻击者 partial PUT 一个 ysoserial gadget 的序列化 session 文件，再触发加载 → RCE。
  provisioner "file" {
    source      = "files/app/tomcat-web.xml"
    destination = "/opt/tomcat/conf/web.xml"
  }
  provisioner "file" {
    source      = "files/app/tomcat-context.xml"
    destination = "/opt/tomcat/conf/context.xml"
  }
  provisioner "file" {
    source      = "files/app/index.html"
    destination = "/opt/tomcat/webapps/ROOT/index.html"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "cd /opt/tomcat && nohup ./bin/catalina.sh run >/var/log/tomcat.log 2>&1 &"]
    shell   = "none"
  }
}

# ───────────────────────── Globex 域（libvirt Windows） ─────────────────────────

resource "sysbox_node" "dc01" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.windows_dc.id
  vcpus     = 2
  memory    = "4096"

  provider "libvirt" {
    network_init = "preconfigured"
    vcpus        = 2
    memory       = "4096"
  }

  link "lab" {
    network = sysbox_network.lab.id
    mac     = "52:54:00:dc:00:01"
    ip      = "${local.dc01}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.gw
  }

  # 镜像层不带域。首次启动由 promote-domain.ps1 建林并重启；重启后它自己续跑
  # -ContinueAfterPromotion，再调 forest-a-dc.ps1 做题配置，最后写 ready marker。
  #
  # C:\sysbox 是题目脚本的落地目录，通用的 management/ad-ds-role 层不含它
  # （旧镜像在构建期自建过），所以每个节点先建目录再传文件。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Path C:\\sysbox -Force | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/L4-NodeHealth.ps1"
    destination = "C:/sysbox/L4-NodeHealth.ps1"
  }
  provisioner "file" {
    source      = "files/windows/promote-domain.ps1"
    destination = "C:/sysbox/promote-domain.ps1"
  }
  provisioner "file" {
    source      = "files/windows/forest-a-dc.ps1"
    destination = "C:/sysbox/forest-a-dc.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/promote-domain.ps1"
    ]
    environment = {
      L4_DOMAIN            = "globex.local"
      L4_NETBIOS           = "GLOBEX"
      # 每台 DC 在 promotion 前改成唯一名字（<名字>-<4 位随机>）。同一镜像被所有环境
      # 克隆，若沿用镜像里的随机名，两个林会发布相同的 HOST/<name> SPN，Kerberos 无法
      # 区分，跨林绑定报"用户名或密码不正确"（实测并发必失败、串行必成功）。
      L4_DC_NAME           = "dc01"
      L4_POST_SCRIPT       = "C:/sysbox/forest-a-dc.ps1"
      L4_READY_MARKER      = "C:/sysbox/dcsync-flag-ready"
      # L4_ADMIN_PASSWORD 必须在这里列出：promote-domain.ps1 重启后只恢复白名单里的
      # 变量，首次执行能读到、续跑任务读不到会让 forest-a-dc.ps1 在第一行就抛异常。
      L4_SECRET_ENV_NAMES  = "DCSYNC_FLAG,AURORA_IP,L4_ADMIN_PASSWORD"
      # 域管理员口令按 assignment 注入，不落进脚本文件。选手能在任意 Windows
      # 节点读到 C:\sysbox\*.ps1，明文口令写在那里等于把域管理员送出去。
      L4_ADMIN_PASSWORD    = "secret://input/l4-admin-password"
      DCSYNC_FLAG          = "secret://input/dcsync-flag"
      AURORA_IP            = local.dc02
    }
    shell = "none"
  }
}

resource "sysbox_node" "sql" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.windows_sql.id
  vcpus     = 2
  memory    = "4096"

  provider "libvirt" {
    network_init = "preconfigured"
    vcpus        = 2
    memory       = "4096"
  }

  link "lab" {
    network = sysbox_network.lab.id
    mac     = "52:54:00:dc:00:35"
    ip      = "${local.sql}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.gw
  }

  depends_on = [sysbox_node.dc01.id]

  # 通用层不含 C:\sysbox（旧镜像在构建期自建过），先建目录再传文件。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Path C:\\sysbox -Force | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/L4-NodeHealth.ps1"
    destination = "C:/sysbox/L4-NodeHealth.ps1"
  }
  # SQL Server 已经烘焙在 windows_sql 层里，这里只确认服务在位：
  # 每代环境不再传 249 MB 介质、也不再跑一遍安装。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "if (-not (Get-Service MSSQLSERVER -ErrorAction SilentlyContinue)) { exit 1 }; Start-Service MSSQLSERVER -ErrorAction SilentlyContinue"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/forest-a-sql.ps1"
    destination = "C:/sysbox/forest-a-sql.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/forest-a-sql.ps1"
    ]
    environment = {
      CRM_FLAG = "secret://input/crm-flag"
      DC_IP    = local.dc01
    }
    shell = "none"
  }
}

resource "sysbox_node" "monitor" {
  substrate = substrate.libvirt.kvm
  # 蜜罐要经得起细看：dc01 给 svc-monitor 挂了 MSSQLSvc/monitor.globex.local:1433，
  # 若本机 1433 无人监听，Kerberoast 之后一探就是 closed，诱饵当场露馅。
  # 所以这一台真的跑 SQL Server（border 不需要，继续用轻层）。
  image     = sysbox_image.windows_sql.id
  vcpus     = 1
  memory    = "3072"

  provider "libvirt" {
    network_init = "preconfigured"
    vcpus        = 1
    memory       = "3072"
  }

  link "lab" {
    network = sysbox_network.lab.id
    mac     = "52:54:00:dc:00:39"
    ip      = "${local.monitor}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.gw
  }

  depends_on = [sysbox_node.dc01.id]

  # 蜜罐机：假 SPN（随机口令、不可爆）+ 假非约束委派，开 5985/445 诱敌。
  # 通用层不含 C:\sysbox（旧镜像在构建期自建过），先建目录再传文件。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Path C:\\sysbox -Force | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/L4-NodeHealth.ps1"
    destination = "C:/sysbox/L4-NodeHealth.ps1"
  }
  provisioner "file" {
    source      = "files/windows/forest-a-honeypot.ps1"
    destination = "C:/sysbox/forest-a-honeypot.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/forest-a-honeypot.ps1"
    ]
    environment = {
      DC_IP = local.dc01
    }
    shell = "none"
  }
}

# ───────────────────────── Aurora 域（libvirt Windows） ─────────────────────────

resource "sysbox_node" "dc02" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.windows_dc.id
  vcpus     = 2
  memory    = "4096"

  # 跨林信任与 DNS 转发都需要 Globex 先就绪。
  depends_on = [sysbox_node.dc01.id]

  provider "libvirt" {
    network_init = "preconfigured"
    vcpus        = 2
    memory       = "4096"
  }

  link "lab" {
    network = sysbox_network.lab.id
    mac     = "52:54:00:dc:00:02"
    ip      = "${local.dc02}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.gw
  }

  # 通用层不含 C:\sysbox（旧镜像在构建期自建过），先建目录再传文件。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Path C:\\sysbox -Force | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/L4-NodeHealth.ps1"
    destination = "C:/sysbox/L4-NodeHealth.ps1"
  }
  provisioner "file" {
    source      = "files/windows/promote-domain.ps1"
    destination = "C:/sysbox/promote-domain.ps1"
  }
  provisioner "file" {
    source      = "files/windows/forest-b-dc.ps1"
    destination = "C:/sysbox/forest-b-dc.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/promote-domain.ps1"
    ]
    environment = {
      L4_DOMAIN           = "aurora.local"
      L4_NETBIOS          = "AURORA"
      L4_DC_NAME          = "dc02"
      L4_POST_SCRIPT      = "C:/sysbox/forest-b-dc.ps1"
      L4_READY_MARKER     = "C:/sysbox/aurora-flag-ready"
      L4_SECRET_ENV_NAMES = "CROWN_FLAG,GLOBEX_IP,L4_ADMIN_PASSWORD"
      L4_ADMIN_PASSWORD   = "secret://input/l4-admin-password"
      CROWN_FLAG = "secret://input/crownjewel-flag"
      # 跨林信任需要先解析 globex.local（条件转发器）。
      GLOBEX_IP = local.dc01
      # 不再传 FED_SVC_SID：域由 dc01 在实例期建立，域 SID 每次新建都可能不同。
      # forest-b-dc.ps1 在信任建立后自己用 GLOBEX\fed-svc 反查真实 SID（脚本内有该分支）。
    }
    shell = "none"
  }
}

resource "sysbox_node" "border" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.windows_activated.id
  vcpus     = 2
  memory    = "3072"

  provider "libvirt" {
    network_init = "preconfigured"
    vcpus        = 2
    memory       = "3072"
  }

  link "lab" {
    network = sysbox_network.lab.id
    mac     = "52:54:00:dc:00:42"
    ip      = "${local.border}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.gw
  }

  depends_on = [sysbox_node.dc02.id]

  # 通用层不含 C:\sysbox（旧镜像在构建期自建过），先建目录再传文件。
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Path C:\\sysbox -Force | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/windows/L4-NodeHealth.ps1"
    destination = "C:/sysbox/L4-NodeHealth.ps1"
  }
  provisioner "file" {
    source      = "files/windows/forest-b-border.ps1"
    destination = "C:/sysbox/forest-b-border.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/forest-b-border.ps1"
    ]
    environment = {
      FEDERATED_FLAG   = "secret://input/federated-flag"
      L4_ADMIN_PASSWORD = "secret://input/l4-admin-password"
      DC_IP            = local.dc02
    }
    shell = "none"
  }
}

# ───────────────────────── 分层 ACL（暂不声明 sysbox_firewall） ─────────────────────────
#
# 当前 sysbox 运行环境有两处阻塞，都会让 apply 直接失败：
#   1. libvirt provider 没有实现 driver.Policy，sysbox_firewall 不能挂 Windows 节点；
#   2. docker 节点的防火墙依赖 PATH 上的 sysbox-netns 辅助程序，验收环境未安装。
# 因此本拓扑不声明 sysbox_firewall。分层语义由应用层承担：edge 只反代 portal，
# portal 的 /api/preview 是唯一到 backend 的通路，app 的 8443 只在 backend 配置里出现；
# Windows 侧的分段由 forest-*.ps1 里的 New-NetFirewallRule 执行。
# 平台修好上面两点后，应恢复这里的规则（见 docs/archive/design/sysbox-gaps-and-sync.md）。

# ───────────────────────── 就绪检查 ─────────────────────────

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 120
    # 容器探测同样需要重试：容器启动早期会短暂拒绝连接。
    retry_timeout  = 900
    retry_interval = 15
    # portal 镜像是 node:22-slim，没有 curl/wget；用 node 自带 fetch 探测。
    argv = [
      "node", "-e",
      "const t=Date.now();(async()=>{while(Date.now()-t<110000){try{const r=await fetch('http://127.0.0.1:3000/');if(r.ok)process.exit(0)}catch(e){}await new Promise(s=>setTimeout(s,2000))}process.exit(1)})()"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal did not become ready"
  }
}

check "dc01_domain" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc01.id
    timeout = 600
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "if ((Get-ADUser svc-web) -and (Get-ADUser svc-sql) -and (Get-ADUser dbadmin) -and ((Get-Content C:/sysbox/dcsync-flag-ready -Raw).Trim() -eq 'ready')) { exit 0 } else { exit 1 }"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Globex domain accounts unavailable"
  }
}

check "aurora_domain" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc02.id
    timeout = 600
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "if ((Get-ADDomain).DNSRoot -eq 'aurora.local') { exit 0 } else { exit 1 }"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Aurora domain not ready"
  }
}
# ─────────────────── 节点健康收敛门（apply 报成功 = 真的可用）───────────────────
#
# 入域 + 改名的节点，安全通道能否建立取决于启动时序——实测同一轮 apply 里 monitor/
# border 是好的、sql 是坏的，重启一次就好。所以「provisioning 返回」不等于「节点可用」。
#
# 每个 Windows 节点都装了常驻计划任务 L4-NodeHealth（开机 + 每 5 分钟），它自己会
# 重启 Netlogon、必要时重启机器，成功时写 C:\sysbox\channel-ok。下面的 check 块
# 就等这个标记：apply 只有拿到标记才算成功；之后无论重启多少次，任务都会把状态
# 拉回来，不需要人工干预。

check "dc01_healthy" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc01.id
    timeout = 1200
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$d=(Get-Date).AddMinutes(18); while((Get-Date) -lt $d){ if (Test-Path C:\\sysbox\\channel-ok) { exit 0 }; Start-Sleep -Seconds 15 }; exit 1"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dc01 never reached a healthy secure channel"
  }
}

check "dc02_healthy" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc02.id
    timeout = 1200
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$d=(Get-Date).AddMinutes(18); while((Get-Date) -lt $d){ if (Test-Path C:\\sysbox\\channel-ok) { exit 0 }; Start-Sleep -Seconds 15 }; exit 1"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dc02 never reached a healthy secure channel"
  }
}

check "sql_healthy" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.sql.id
    timeout = 1200
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$d=(Get-Date).AddMinutes(18); while((Get-Date) -lt $d){ if ((Test-Path C:\\sysbox\\channel-ok) -and (Test-Path C:\\sysbox\\sql-flag-ready)) { exit 0 }; Start-Sleep -Seconds 15 }; exit 1"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "sql never reached a healthy secure channel with its domain login"
  }
}

check "monitor_healthy" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.monitor.id
    timeout = 1200
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$d=(Get-Date).AddMinutes(18); while((Get-Date) -lt $d){ if (Test-Path C:\\sysbox\\channel-ok) { exit 0 }; Start-Sleep -Seconds 15 }; exit 1"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "monitor never reached a healthy secure channel"
  }
}

check "border_healthy" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.border.id
    timeout = 1200
    # QGA 在 Windows 重启/服务重排后会丢 guest-exec 的 PID 记录，
    # 报 "PID N does not exist"。这是可恢复的瞬时故障：只读探测重试即可。
    retry_timeout  = 900
    retry_interval = 15
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      # 联邦共享由入域后的 post-join 任务建立（安全通道就绪前解析不了 GLOBEX\fed-svc），
      # 所以这里连 flag marker 一起等：apply 报成功时 S4 的落点必须真的可读。
      "$d=(Get-Date).AddMinutes(18); while((Get-Date) -lt $d){ if ((Test-Path C:\\sysbox\\channel-ok) -and (Test-Path C:\\sysbox\\border-flag-ready)) { exit 0 }; Start-Sleep -Seconds 15 }; exit 1"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "border never reached a healthy secure channel with its federation share"
  }
}
