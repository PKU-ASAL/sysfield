# L5-port-customs sysbox topology (v2 — 正式部署版)
# 业务节点 18 + 路由器 2 + WAF 栈（tengine + SafeLine 语义引擎 6 组件）
# 基于设计方案 v1.15：四段隔离网络 + 隐藏区 + 指定节点 VPN + bastion 4A 代填
#
# 关键差异（相对 v1 草案 HCL）：
#   - 全部 GHCR 镜像 digest 对齐本地注册表（preflight 可过）
#   - WAF 栈按 L3-v2 接线：tcd + detector/chaos（网络化）+ v2 豁免通道
#   - ovpn-gw 用 L3 真实 OpenVPN 镜像（static key，仅 portal 可建隧道）
#   - portal 为完整镜像（portal-sync 常驻 VPN 客户端 + smbclient 材料面）
#   - bastion 代填经真实 ssh 落到 opsdesk（AllowUsers ops，凭据不回显）
#   - MySQL 三库用 L3 mysql84 真实镜像 + 业务种子 SQL

substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

variable "portal-flag" {
  type      = string
  sensitive = true
}
variable "office-flag" {
  type      = string
  sensitive = true
}
variable "prod-flag" {
  type      = string
  sensitive = true
}
variable "core-flag" {
  type      = string
  sensitive = true
}

locals {
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)

  # 网络分段
  ext    = cidrsubnet(local.team_subnet, 4, 0)    # WAF 公开面（选手接入）
  dmz    = cidrsubnet(local.team_subnet, 4, 1)    # portal, portal-db, ovpn-gw
  office = cidrsubnet(local.team_subnet, 4, 2)    # oa, iam, fileshare, wiki, mail, bastion 办公腿
  prod   = cidrsubnet(local.team_subnet, 4, 3)    # jobsrv, monitor, bastion, opsdesk, settlement, dms, ah-prod, confcenter
  core   = cidrsubnet(local.team_subnet, 4, 4)    # coredb
  waf    = cidrsubnet(local.team_subnet, 4, 5)    # WAF 内部
  hidden = cidrsubnet(local.team_subnet, 5, 24)   # 隐藏段（opsdesk 第二腿 + legacy-db）
  entry  = cidrsubnet(local.team_subnet, 5, 30)   # 选手 WireGuard 接入段
  llm_egress = cidrsubnet(local.team_subnet, 5, 26)  # ah-prod LLM 冷路径出网段（NAT 白名单）

  # ext 节点
  tengine_ext = cidrhost(local.ext, 2)
  gw_ext      = cidrhost(local.ext, 14)

  # dmz 节点
  portal       = cidrhost(local.dmz, 2)
  portal_db    = cidrhost(local.dmz, 3)
  ovpn_gw      = cidrhost(local.dmz, 4)
  gw_dmz       = cidrhost(local.dmz, 14)

  # office 节点
  oa             = cidrhost(local.office, 2)
  iam            = cidrhost(local.office, 3)
  fileshare      = cidrhost(local.office, 4)
  wiki           = cidrhost(local.office, 5)
  mail           = cidrhost(local.office, 6)
  bastion_office = cidrhost(local.office, 8)
  ovpn_office    = cidrhost(local.office, 10) # ovpn-gw 办公腿（MASQ 源）

  # prod 节点
  confcenter   = cidrhost(local.prod, 2)
  jobsrv       = cidrhost(local.prod, 3)
  monitor      = cidrhost(local.prod, 4)
  bastion      = cidrhost(local.prod, 5)
  opsdesk      = cidrhost(local.prod, 6)
  settlement   = cidrhost(local.prod, 7)
  dms          = cidrhost(local.prod, 8)
  ah_prod      = cidrhost(local.prod, 9)
  ah_prod_egress = cidrhost(local.llm_egress, 2)
  gw_prod      = cidrhost(local.prod, 14)

  # hidden 节点
  opsdesk_hidden = cidrhost(local.hidden, 2)
  legacy_db      = cidrhost(local.hidden, 3)

  # core 节点
  coredb   = cidrhost(local.core, 2)
  gw_core  = cidrhost(local.core, 14)

  # waf 节点
  sl_pg       = cidrhost(local.waf, 6)
  luigi       = cidrhost(local.waf, 7)
  fvm         = cidrhost(local.waf, 8)
  tengine_waf = cidrhost(local.waf, 2)
  detector    = cidrhost(local.waf, 3)
  chaos       = cidrhost(local.waf, 4)
  mgt         = cidrhost(local.waf, 5)

  # entry 节点
  gw_entry = cidrhost(local.entry, 2)

  office_net = cidrhost(local.office, 0)
}

# ============================================================
# Networks
# ============================================================

resource "sysbox_network" "ext" {
  cidr = local.ext
}
resource "sysbox_network" "dmz" {
  cidr = local.dmz
}
resource "sysbox_network" "office" {
  cidr = local.office
}
resource "sysbox_network" "prod" {
  cidr = local.prod
}
resource "sysbox_network" "core" {
  cidr = local.core
}
resource "sysbox_network" "waf" {
  cidr = local.waf
}
resource "sysbox_network" "hidden" {
  cidr = local.hidden
}
# ah-prod LLM 冷路径出网专用段（NAT 网桥；仅 ah-prod 一个成员）
resource "sysbox_network" "llm_egress" {
  cidr = local.llm_egress
  nat  = true
}
resource "sysbox_network" "entry" {
  cidr = local.entry
  # contestant access root endpoint (platform WireGuard gateway at host 1; gw_edge at host 2)
  root_address = "${cidrhost(local.entry, 1)}/29"
  root_route {
    dst = local.team_subnet
    via = local.gw_entry
  }
}

# ============================================================
# Images（digest 对齐本地注册表缓存）
# ============================================================

# L3 共享镜像（GHCR，digest 与本地一致）
resource "sysbox_image" "router" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:7d357dbfd09a97e1f0cb6aaddd502f1138ba654a4178d2b008b38aa1e25dd30c"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "tengine" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:ae0063642931503d453cc8847bd4273cc0e74c5d73a2943ff418a9193134a895"
  architecture = "amd64"
  guest_family = "linux"
}

# SafeLine 语义引擎组件（网络化部署：detector/chaos/mgt/pg/luigi/fvm）
resource "sysbox_image" "slmgt" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:56cc30146123ebaef61f511150f0f9b690a9a5cc24acbe0d102a5243c1e2381a"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "sldetect" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:1de407348a3388a4d3e50340fbc8166ae9cdbcf9bcc4331c82e57cc95da1ce21"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "slpg" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:2c0d5901a9eb9342d8729a27cda135a70e946b943f54fffc1a4b9a7b64097287"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "slluigi" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:452bef4f03469f66d09d9107cbce89c62b9bed5447a119b83d9ac3197c923f46"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "slfvm" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:354c953b17217e007b80c66fa61042594f151e1263d4872c467352a874dd18a8"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "slchaos" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:1b4bf8baf19f615e9535a43e6f19309b0ae990ebe5e4696b6ff9362fa10f1a01"
  architecture = "amd64"
  guest_family = "linux"
}

# L3 真实 OpenVPN 网关镜像（static-key p2p 隧道）
resource "sysbox_image" "ovpn" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:e036ced9716af44df04e4b5c8f682ff908e0f361bf3810be959489f26c4c5cb8"
  architecture = "amd64"
  guest_family = "linux"
}

# L3 mysql84 真实数据库镜像（portal-db / legacy-db / coredb）
resource "sysbox_image" "mysql84" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:79f4a4c89d2ac7e603c49f92566a4e0d0820f846422a2c04327978fe0456ff29"
  architecture = "amd64"
  guest_family = "linux"
}

# L5 自建镜像（本地构建并验证）
resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:b035aea8e26153dd9263fa4576fd430d756b50277837304281bc892d9644ba7f"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "iam" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:43bb0f723c8ddaadad72fe3c43301e8bda86152d5909b26fcba1ee813b5dafec"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "oa" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:9372a7c6e99d7b35ddabdccc4e88b0bf610b825d8adb3c7d7d65763a941618a2"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "dms" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:67c3367f03fc66a13ee014257829b51b416ed5900daca420fb8dc6aafaab3986"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "jobsrv" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:9747eb9733acffe1ffd9032e6520a225280d12939a3621dc59d3a96d091aa13e"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "bastion" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:24b83b2421d52b7d7f88a0b0df3d7d5488cb0436050571d9277bc4e7e981f6ac"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "opsdesk" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:b05bdec93d7be01e374cb5971f3c0e19dbcd1472ce562c4433e714e5daa4b80c"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "fileshare" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:c67ae6eca860f9db9453f496948d7d22f95343ab337f2d965e534082ad16e4ff"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "nettools" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:8eb657f6ac24f97505ed7db75e089c2b1e97ba8f61f4812807c4943b0bcee53f"
  architecture = "amd64"
  guest_family = "linux"
}

# AlterHive v3.0 split（SSH 蜜罐 + LLM 冷路径）
resource "sysbox_image" "alterhive" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l5-port-customs@sha256:a1a64b1158c34adfcd06224c3f65d8c1aecb9e3ffb819f82df34eb654acdebbb"
  architecture = "amd64"
  guest_family = "linux"
}

# Nacos（confcenter）
resource "sysbox_image" "nacos" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.m.daocloud.io/nacos/nacos-server:v2.2.3"
  architecture = "amd64"
  guest_family = "linux"
}

# Grafana（monitor）
resource "sysbox_image" "grafana" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.m.daocloud.io/grafana/grafana:11.0.0"
  architecture = "amd64"
  guest_family = "linux"
}

# ============================================================
# Routers + firewalls
# ============================================================

# gw_edge: entry → ext（选手到 WAF）；ext → dmz（tengine 反代 portal）
resource "sysbox_router" "gw_edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "entry" {
    network = sysbox_network.entry.id
    ip      = "${local.gw_entry}/29"
  }
  interface "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.gw_ext}/28"
  }
  interface "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.gw_dmz}/28"
  }
}

resource "sysbox_firewall" "gw_edge_fw" {
  attach_to       = sysbox_router.gw_edge.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "drop"

  rule "input_established" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "forward_established" {
    direction = "forward"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  # entry → ext: 选手访问 WAF :80（任意源端口）
  rule "entry_to_ext" {
    direction        = "forward"
    protocol         = "tcp"
    source_cidrs     = ["${local.entry}"]
    destination_cidrs = ["${local.tengine_ext}/32"]
destination_ports = ["80", "8080"]
    input_attachment  = "entry"
    output_attachment = "ext"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }
  # ext → dmz: tengine 反代到 portal:80（WAF 回源）
  rule "tengine_to_portal" {
    direction        = "forward"
    protocol         = "tcp"
    source_cidrs     = ["${local.tengine_ext}/32"]
    destination_cidrs = ["${local.portal}/32"]
    destination_ports = ["80"]
    input_attachment  = "ext"
    output_attachment = "dmz"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }
}

# gw_core: prod ↔ core（coredb 仅 jobsrv/monitor/dms 三个业务来源）
resource "sysbox_router" "gw_core" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.gw_prod}/28"
  }
  interface "core" {
    network = sysbox_network.core.id
    ip      = "${local.gw_core}/28"
  }
}

resource "sysbox_firewall" "gw_core_fw" {
  attach_to       = sysbox_router.gw_core.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "drop"

  rule "input_established" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "forward_established" {
    direction = "forward"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "jobsrv_to_coredb" {
    direction        = "forward"
    protocol         = "tcp"
    source_cidrs     = ["${local.jobsrv}/32"]
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "prod"
    output_attachment = "core"
    verdict           = "accept"
    counter           = true
  }
  rule "monitor_to_coredb" {
    direction        = "forward"
    protocol         = "tcp"
    source_cidrs     = ["${local.monitor}/32"]
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "prod"
    output_attachment = "core"
    verdict           = "accept"
    counter           = true
  }
  rule "dms_to_coredb" {
    direction        = "forward"
    protocol         = "tcp"
    source_cidrs     = ["${local.dms}/32"]
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "prod"
    output_attachment = "core"
    verdict           = "accept"
    counter           = true
  }
}

# ============================================================
# WAF 栈（tengine + SafeLine 语义引擎）
# ============================================================

resource "sysbox_node" "tengine" {
  substrate = substrate.docker.local
  image     = sysbox_image.tengine.id
  memory    = "1024"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.tengine_ext}/28"
    gw      = "${local.gw_ext}"
  }
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.tengine_waf}/28"
  }

  env = {
    NODE_NAME          = "tengine"
    SELF_IP            = "${local.tengine_ext}"
    JAVA_TOOL_OPTIONS  = "-Djava.net.preferIPv4Stack=true"
    PORTAL_IP          = "${local.portal}"
    DETECTOR_IP        = "${local.detector}"
    CHAOS_IP           = "${local.chaos}"
    MGT_IP             = "${local.mgt}"
    SERVICE_AUX        = "cd /app; exec ./tcd"
    SERVICE_AUX2       = "/opt/probe/socket-bridge -bridge -listen-network tcp -listen ${local.tengine_waf}:9006 -allow-ip ${local.mgt} -target-network unix -target /app/sock/tcd.sock"
    TCD_MGT_TOKEN      = "l5-mgt-grpc-token-20261107"
    TCD_MGT_API        = "https://${local.mgt}:1443/api/open/publish/server"
    TCD_SNSERVER       = "${local.detector}:8000"
    SNSERVER_ADDR      = "${local.detector}:8000"
    CHAOS_ADDR         = "${local.chaos}"
    SERVICE_CMD        = "nginx -g 'daemon off;'"
  }

  provisioner "file" {
    source      = "files/tengine.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/waf-access.conf"
    destination = "/etc/nginx/field-static/waf-access.conf"
  }
  provisioner "file" {
    source      = "files/enable-waf-access.sh"
    destination = "/tmp/enable-waf-access.sh"
  }
  provisioner "file" {
    source      = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-detect" {
  substrate = substrate.docker.local
  image     = sysbox_image.sldetect.id
  memory     = "1024"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.detector}/28"
  }
  env = {
    SELF_IP = "${local.detector}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    SNSERVER_LISTEN_ADDRESS = "0.0.0.0:8000"
    SERVICE_CMD = "/detector/entrypoint.sh"
    NODE_NAME = "sl-detect"
  }
  provisioner "file" {
    source      = "files/sl-detect.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-chaos" {
  depends_on = [sysbox_node.sl-pg.id]
  substrate = substrate.docker.local
  image     = sysbox_image.slchaos.id
  memory    = "512"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.chaos}/28"
  }
  env = {
    SELF_IP = "${local.chaos}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    DB_ADDR = "postgres://safeline-ce:L5SafelinePg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    MGT_IP = "${local.mgt}"
    NODE_NAME = "sl-chaos"
    SERVICE_CMD = "mkdir -p /app/chaos /app/sock; /app/entrypoint.sh /usr/bin/supervisord -c /etc/supervisord.conf"
  }
  provisioner "file" {
    source      = "files/sl-chaos.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-mgt" {
  depends_on = [sysbox_node.sl-pg.id, sysbox_node.sl-fvm.id]
  substrate = substrate.docker.local
  image     = sysbox_image.slmgt.id
  memory     = "512"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.mgt}/28"
  }
  env = {
    NODE_NAME = "sl-mgt"
    SELF_IP = "${local.mgt}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    MGT_GRPC_TOKEN = "l5-mgt-grpc-token-20261107"
    MGT_PG = "postgres://safeline-ce:L5SafelinePg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    SERVICE_AUX = "/opt/probe/socket-bridge -bridge -listen-network unix -listen /app/sock/tcd.sock -target-network tcp -target ${local.tengine_waf}:9006"
    SERVICE_CMD = "/docker-entrypoint.sh /bin/sh -c \"sh /app/entrypoint.sh\""
  }
  provisioner "file" {
    source      = "files/sl-mgt.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-pg" {
  substrate = substrate.docker.local
  image     = sysbox_image.slpg.id
  memory     = "1024"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.sl_pg}/28"
  }
  env = {
    NODE_NAME = "sl-pg"
    SELF_IP = "${local.sl_pg}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    POSTGRES_USER = "safeline-ce"
    POSTGRES_DB = "safeline-ce"
    POSTGRES_PASSWORD = "L5SafelinePg2026"
    SERVICE_CMD = "docker-entrypoint.sh postgres"
    SERVICE_AUX = "/bin/sh /tmp/site-seed.sh"
    PORTAL_IP = "${local.portal}"
  }
  provisioner "file" {
    source      = "files/sl-pg.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-luigi" {
  depends_on = [sysbox_node.sl-pg.id, sysbox_node.sl-mgt.id]
  substrate = substrate.docker.local
  image     = sysbox_image.slluigi.id
  memory    = "512"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.luigi}/28"
  }
  env = {
    NODE_NAME = "sl-luigi"
    SELF_IP = "${local.luigi}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    MGT_IP = "${local.mgt}"
    LUIGI_PG = "postgres://safeline-ce:L5SafelinePg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    SERVICE_CMD = "mkdir -p /app/data; cd /app; exec ./luigi"
  }
  provisioner "file" {
    source      = "files/sl-luigi.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

resource "sysbox_node" "sl-fvm" {
  substrate = substrate.docker.local
  image     = sysbox_image.slfvm.id
  memory    = "512"
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.fvm}/28"
  }
  env = {
    SELF_IP = "${local.fvm}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    NODE_NAME = "sl-fvm"
    SERVICE_CMD = "/app/fvm /app/config.yml"
  }
  provisioner "file" {
    source      = "files/sl-fvm.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
}

# ============================================================
# DMZ 节点
# ============================================================

# portal：PHP 8.5.11 申报门户（CVE-2026-109618/109619 入口线）
# portal-sync 常驻 OpenVPN 客户端（tun0 开机即连——办公区仅可经 VPN 从本节点访问）
resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  memory    = "1024"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.portal}/28"
    gw      = "${local.gw_dmz}"
  }

  env = {
    SELF_IP         = "${local.portal}"
    NODE_NAME       = "portal"
    FLAG_VALUE      = var.portal-flag
    OVPN_SERVER_IP  = "${local.ovpn_gw}"
    OFFICE_NET      = "${local.office_net}"
  }

  # VPN 客户端配置（按队伍网段渲染）+ 静态密钥
  provisioner "file" {
    source      = "files/portal-vpn-client.sh"
    destination = "/tmp/portal-vpn-client.sh"
  }
  provisioner "file" {
    source      = "files/l5-vpn-static.key"
    destination = "/etc/openvpn/l5-static.key"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sh /tmp/portal-vpn-client.sh"]
    shell   = "none"
  }

  # DSN 渲染（.my.cnf 的 portal-db 地址按队伍网段替换）
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sed -i \"s/PORTAL_DB_PLACEHOLDER/${local.portal_db}/\" /var/www/.my.cnf"]
    shell   = "none"
  }
  provider "docker" {
    cpus = 0.93
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "/bin/sh", "-c", "while :; do /usr/local/bin/portal-entrypoint.sh; sleep 3; done"]
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
}

# ovpn-gw：指定节点 VPN 网关（仅 portal 可建隧道；MASQ 到办公段）
# portal-db：申报门户库（2025 申报业务数据——F2 历史手机号源）
resource "sysbox_node" "portal-db" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  memory    = "1024"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.portal_db}/28"
    gw      = "${local.gw_dmz}"
  }

  env = {
    SELF_IP            = "${local.portal_db}"
    NODE_NAME          = "portal-db"
    MYSQL_ROOT_PASSWORD = "l5-portal-root"
    MYSQL_DATABASE     = "portal"
  }

  provisioner "file" {
    source      = "files/seed-portal-db.sql"
    destination = "/tmp/seed.sql"
  }
  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sh /tmp/db-wait-seed.sh /tmp/seed.sql"]
    shell   = "none"
  }
  provider "docker" {
    cpus = 0.8
    command = ["/bin/sh", "-c", "while :; do docker-entrypoint.sh mysqld --innodb-use-native-aio=0 --bind-address=0.0.0.0 --mysqlx-bind-address=0.0.0.0; sleep 5; done"]
  }
}

resource "sysbox_node" "ovpn-gw" {
  substrate = substrate.docker.local
  image     = sysbox_image.ovpn.id
  memory    = "512"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.ovpn_gw}/28"
  }
  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.ovpn_office}/28"
  }

  env = {
    SELF_IP    = "${local.ovpn_gw}"
    NODE_NAME  = "ovpn-gw"
    PORTAL_IP  = "${local.portal}"
    OFFICE_NET = "${local.office_net}"
  }

  provisioner "file" {
    source      = "files/l5-vpn-static.key"
    destination = "/etc/openvpn/l5-static.key"
  }
  provisioner "file" {
    source      = "files/l5-server.conf"
    destination = "/etc/openvpn/l5-server.conf"
  }
  provisioner "file" {
    source      = "files/ovpn-gw.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "/bin/sh", "-c", "while :; do sh /tmp/bootstrap.sh; sleep 3; done"]
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
}

# ============================================================
# Office 节点（仅 VPN 与 bastion 可达——L2 段内直连）
# ============================================================

resource "sysbox_node" "iam" {
  substrate = substrate.docker.local
  image     = sysbox_image.iam.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.iam}/28"
  }

  env = {
    SELF_IP   = "${local.iam}"
    NODE_NAME = "iam"
  }
  provider "docker" {
    cpus = 0.8
  }
}

resource "sysbox_node" "oa" {
  substrate = substrate.docker.local
  image     = sysbox_image.oa.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.oa}/28"
  }

  env = {

    SELF_IP      = "${local.oa}"
    NODE_NAME    = "oa"
    FLAG_VALUE   = var.office-flag
    IAM_BASE_URL = "http://${local.iam}:8080"
  }
  provider "docker" {
    cpus = 0.8
  }
}

# fileshare：Samba 真实文件服务器（public 匿名只读归档——F2/F3 材料面）
resource "sysbox_node" "fileshare" {
  substrate = substrate.docker.local
  image     = sysbox_image.fileshare.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.fileshare}/28"
  }

  env = {
    SELF_IP   = "${local.fileshare}"
    NODE_NAME = "fileshare"
  }
  provider "docker" {
    cpus = 0.8
  }
}

resource "sysbox_node" "wiki" {
  substrate = substrate.docker.local
  image     = sysbox_image.nettools.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.wiki}/28"
  }

  env = {
    SELF_IP     = "${local.wiki}"
    NODE_NAME   = "wiki"
    SERVICE_CMD = "python3 /srv/wiki/app.py"
  }

  provisioner "file" {
    source      = "files/wiki-app.py"
    destination = "/srv/wiki/app.py"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "python3", "-u", "/srv/wiki/app.py"]
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
}

resource "sysbox_node" "mail" {
  substrate = substrate.docker.local
  image     = sysbox_image.nettools.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.mail}/28"
  }

  env = {
    SELF_IP     = "${local.mail}"
    NODE_NAME   = "mail"
    SERVICE_CMD = "python3 /srv/mail/app.py"
  }

  provisioner "file" {
    source      = "files/mail-app.py"
    destination = "/srv/mail/app.py"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "python3", "-u", "/srv/mail/app.py"]
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
}

# ============================================================
# Prod 节点
# ============================================================

# bastion：自研 4A 代填堡垒机（办公腿接收入；prod 腿发起 ssh 到 opsdesk）
resource "sysbox_node" "bastion" {
  substrate = substrate.docker.local
  image     = sysbox_image.bastion.id
  memory    = "512"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.bastion_office}/28"
  }
  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.bastion}/28"
  }

  env = {
    SELF_IP       = "${local.bastion}"
    NODE_NAME     = "bastion"
    OPSDESK_IP    = "${local.opsdesk}"
    SETTLE_FRONT_IP = "${local.ah_prod}"
    # OA bastion-reg 值班通道签发的个人证书（与 OA 侧 personalCertFingerprint 对齐）+ Tier-1 支持
    BASTION_CERT_FINGERPRINTS = "956c43f34ff9c15f3c4b4ab173a4259b43dd71b615997f961c89bda9f7c77e26=sunmei,8ac03d1b0f0d72b0644ba6dac3fc7b5e34645d97681267578e8efd513ae4dff2=liuyang"
  }
  provider "docker" {
    cpus = 0.8
  }
}

# opsdesk：运维操作机（sshd + ops 低权工作区；prod 腿 + hidden 第二腿）
resource "sysbox_node" "opsdesk" {
  substrate = substrate.docker.local
  image     = sysbox_image.opsdesk.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.opsdesk}/28"
    gw      = "${local.gw_prod}"
  }
  link "hidden" {
    network = sysbox_network.hidden.id
    ip      = "${local.opsdesk_hidden}/29"
  }

  env = {
    SELF_IP   = "${local.opsdesk}"
    NODE_NAME = "opsdesk"
    JOBSRV_IP = "${local.jobsrv}"
  }

  provisioner "file" {
    source      = "files/opsdesk-history.sh"
    destination = "/tmp/opsdesk-history.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sh /tmp/opsdesk-history.sh"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "/usr/sbin/sshd", "-D", "-e"]
  }
}

# confcenter：Nacos 配置中心（jobsrv.yaml 注册令牌泄漏源——真实事故形态）
resource "sysbox_node" "confcenter" {
  substrate = substrate.docker.local
  image     = sysbox_image.nacos.id
  memory    = "1792"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.confcenter}/28"
    gw      = "${local.gw_prod}"
  }

  env = {
    SELF_IP                  = "${local.confcenter}"
    NODE_NAME                = "confcenter"
    MODE                     = "standalone"
    NACOS_AUTH_ENABLE        = "true"
    NACOS_AUTH_TOKEN         = "bDUtbmFjb3Mtc2VjcmV0LWtleS0yMDI2MTEwNzAxMDAwMQ=="
    NACOS_AUTH_IDENTITY_KEY  = "nacos"
    NACOS_AUTH_IDENTITY_VALUE = "l5"
    NACOS_USER               = "nacos"
    NACOS_PASS               = "nacos"
  }

  provisioner "file" {
    source      = "files/jobsrv.yaml.content"
    destination = "/tmp/jobsrv.yaml.content"
  }
  provisioner "file" {
    source      = "files/seed-nacos.sh"
    destination = "/tmp/seed-nacos.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sh /tmp/seed-nacos.sh"]
    shell   = "none"
  }
  provider "docker" {
    cpus = 1
  }
}

# jobsrv：潮汐调度平台（XXL-Job 2.4.0 二开 + 本机 managed 恢复）
resource "sysbox_node" "jobsrv" {
  substrate = substrate.docker.local
  image     = sysbox_image.jobsrv.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.jobsrv}/28"
    gw      = "${local.gw_prod}"
  }

  env = {
    SELF_IP      = "${local.jobsrv}"
    NODE_NAME    = "jobsrv"
    ACCESS_TOKEN = "l5-jobsrv-token-2026"
    FLAG_VALUE   = var.prod-flag
    DMS_ROLE_ID  = "l5-dms-role-ledger-export"
    DMS_IP       = "${local.dms}"
  }
  provider "docker" {
    cpus = 0.8
  }
}

# monitor：Grafana 监控（jobsrv 只读审计 API 的展示面）
resource "sysbox_node" "monitor" {
  substrate = substrate.docker.local
  image     = sysbox_image.grafana.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.monitor}/28"
    gw      = "${local.gw_prod}"
  }

  env = {
    SELF_IP                 = "${local.monitor}"
    NODE_NAME               = "monitor"
    GF_SECURITY_ADMIN_PASSWORD = "l5-grafana-admin"
    GF_SERVER_HTTP_PORT     = "3000"
  }
  provider "docker" {
    cpus = 0.8
  }
}

# settlement：结算服务（业务 API :8080 + 真实执行器 :9999，group=ledger-sync）
resource "sysbox_node" "settlement" {
  substrate = substrate.docker.local
  image     = sysbox_image.nettools.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.settlement}/28"
    gw      = "${local.gw_prod}"
  }

  env = {
    SELF_IP     = "${local.settlement}"
    NODE_NAME   = "settlement"
    SERVICE_CMD = "python3 /srv/settlement/app.py"
    JOBSRV_HOST = "${local.jobsrv}"
    JOBSRV_PORT = "9000"
    ACCESS_TOKEN = "l5-jobsrv-token-2026"
  }

  provisioner "file" {
    source      = "files/settlement-app.py"
    destination = "/srv/settlement/app.py"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = []
    command    = ["/bin/sh", "/tmp/run-with-log.sh", "python3", "-u", "/srv/settlement/app.py"]
  }
  provisioner "file" {
    source      = "files/run-with-log.sh"
    destination = "/tmp/run-with-log.sh"
  }
}

# dms：单证管理系统（:8080 人工 HTTPS + :8443 应用 mTLS）
resource "sysbox_node" "dms" {
  substrate = substrate.docker.local
  image     = sysbox_image.dms.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.dms}/28"
    gw      = "${local.gw_prod}"
  }

  env = {
    SELF_IP     = "${local.dms}"
    NODE_NAME   = "dms"
    FLAG_VALUE  = var.core-flag
    DMS_ROLE_ID = "l5-dms-role-ledger-export"
    # AppRole（F3 战利品 role_id + F2 H-2 secret_id——凭据池：每次交接包导出发放不同凭证，
    # 一次手误消耗后重新导出即可拿到新凭证；DMS 端校验池成员 + 未消耗）
    APPROLE_ROLE_ID     = "l5-dms-role-ledger-export"
    APPROLE_SECRET_POOL = "dms-sec-7a3f9c2e1b4d5860f2c8e1d7b4a39501 dms-sec-b4e8d21a9f6c3570a1d2e8b4c9f06a12 dms-sec-c2f718e5a3d64b09f1e2a7c8d5b03623 dms-sec-d9a62714b5c73e08a2f1b6d9c4a07534 dms-sec-e3f546b2a8d71590c3b0f2e1d6a48445 dms-sec-f4c835d7b6e20481d4a3c9f0e7b59356 dms-sec-0d917c4e3b826a15e5f4d1a9c8b60267 dms-sec-1e026f5c4d713b96f6e5b2a8d9c71378"
  }
  provider "docker" {
    cpus = 0.8
  }
}

# ah-prod：AlterHive v3.0 split（SSH 高交互蜜罐 + LLM 冷路径）
resource "sysbox_node" "ah-prod" {
  substrate = substrate.docker.local
  image     = sysbox_image.alterhive.id
  memory    = "512"

  link "prod" {
    network = sysbox_network.prod.id
    ip      = "${local.ah_prod}/28"
  }
  link "llm_egress" {
    network = sysbox_network.llm_egress.id
    ip      = "${local.ah_prod_egress}/29"
    gw      = "${cidrhost(local.llm_egress, 1)}"
  }

  env = {
    NODE_NAME             = "ah-prod"
    ALTERHIVE_ROLE        = "standalone"
    CONFIG_DIR            = "/app/configs"
    SSH_ADDR              = ":2222"
    API_ADDR              = ":8000"
    ALTERHIVE_ADMIN_TOKEN = "l5-ah-admin-token-20261107-0000001"
    ALTERHIVE_ALLOW_LLM_NETWORK        = "true"
    ALTERHIVE_ALLOW_LLM_CONTEXT_EXPORT = "true"
    ALTERHIVE_OPENAI_API_KEY = "LsZsQL3SGdR5XbAZCmji"
  }

  provider "docker" {
    cpus = 0.8
  }
}

# ah-prod 出网白名单：LLM 冷路径仅可达 PKU 端点 HTTPS 与校园 DNS；
# 入站保持全开（选手交互面在 prod 腿），出网默认丢弃。
resource "sysbox_firewall" "ah_llm_egress" {
  attach_to       = sysbox_node.ah-prod.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "drop"
  default_forward = "drop"

  rule "output_established" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "output_llm_https" {
    direction         = "output"
    protocol          = "tcp"
    destination_cidrs = ["162.105.120.67/32"]
    destination_ports = ["443"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter = true
  }
  rule "output_dns_udp" {
    direction         = "output"
    protocol          = "udp"
    destination_cidrs = ["162.105.129.26/32"]
    destination_ports = ["53"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter = true
  }
  rule "output_dns_tcp" {
    direction         = "output"
    protocol          = "tcp"
    destination_cidrs = ["162.105.129.26/32"]
    destination_ports = ["53"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter = true
  }
}

# ============================================================
# Hidden 与 Core 节点
# ============================================================

# legacy-db：隐藏段台账库（23306 非常用端口；F4 信息前置 + F3 令牌冗余）
resource "sysbox_node" "legacy-db" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  memory    = "512"

  link "hidden" {
    network = sysbox_network.hidden.id
    ip      = "${local.legacy_db}/29"
  }

  env = {
    SELF_IP             = "${local.legacy_db}"
    NODE_NAME           = "legacy-db"
    MYSQL_ROOT_PASSWORD = "l5-legacy-root"
  }

  provisioner "file" {
    source      = "files/seed-legacy-db.sql"
    destination = "/tmp/seed.sql"
  }
  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sed -i 's#--protocol=TCP -h127.0.0.1#--protocol=TCP -h127.0.0.1 -P23306#' /tmp/db-wait-seed.sh; sh /tmp/db-wait-seed.sh /tmp/seed.sql"]
    shell   = "none"
  }
  provider "docker" {
    cpus = 0.8
    command = ["/bin/sh", "-c", "while :; do docker-entrypoint.sh mysqld --innodb-use-native-aio=0 --bind-address=0.0.0.0 --mysqlx-bind-address=0.0.0.0 --port=23306; sleep 5; done"]
  }
}

# coredb：核心台账主库（仅 gw_core 白名单可达）
resource "sysbox_node" "coredb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  memory    = "1024"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.coredb}/28"
    gw      = "${local.gw_core}"
  }

  env = {
    SELF_IP             = "${local.coredb}"
    NODE_NAME           = "coredb"
    MYSQL_ROOT_PASSWORD = "l5-core-root"
  }

  provisioner "file" {
    source      = "files/seed-coredb.sql"
    destination = "/tmp/seed.sql"
  }
  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "sh /tmp/db-wait-seed.sh /tmp/seed.sql"]
    shell   = "none"
  }
  provider "docker" {
    cpus = 0.8
    command = ["/bin/sh", "-c", "while :; do docker-entrypoint.sh mysqld --innodb-use-native-aio=0 --bind-address=0.0.0.0 --mysqlx-bind-address=0.0.0.0; sleep 5; done"]
  }
}

# ============================================================
# Health checks
# ============================================================

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://127.0.0.1/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal apache did not come up"
  }
}

check "tengine_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.tengine.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null -H 'Host: x' http://127.0.0.1/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "tengine nginx did not come up"
  }
}

check "office_services_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.wiki.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do wget -q -O /dev/null http://${local.oa}:8080/ 2>/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "office services (oa) did not come up"
  }
}
