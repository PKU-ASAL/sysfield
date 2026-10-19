# 杉数科技办公内网 —— L3 多区路由拓扑 + 树状攻击图 + 蜜罐。
#
# 剧情：选手从互联网侧唯一入口 portal（企业官网 SPA）开始，分析前端 JS bundle
# 发现隐藏反代路径，打穿后端 Struts2（S2-045）进入 DMZ，随后凭散落凭据逐跳
# 深入办公区、研发区，最终经受限跳板机进入核心区拿到主 flag。
#
# 攻击图（树状，含蜜罐与支线）：
#
#   portal SPA ──JS bundle──▶ /internal/api/v2/ 反代 ──▶ api (Struts2 S2-045, flag1)
#     │                        │
#     │                        ├─ 翻主机笔记: 论坛地址+员工账号+论坛库 root 口令+监控地址
#     │                        ▼
#     │   blog (Drupal 7.31 蜜罐, 可打穿但只有假 flag, 不通任何内网)
#     │                        ▼
#     │   forum (Discuz X3.4: 登录→私信线索→文件删除→重装注入 RCE www-data
#     │            → SUID php 提权, flag2)
#     │                        │
#     │                        ▼ 私信: gitea 地址 + 同密码账号
#     │   gitea (1.4.0: 私有仓库→Jenkins 凭据; 自授权 git hook RCE git 用户, flag3)
#     │                        │ 仓库 secrets.txt: jenkins-ci 账号
#     │                        ▼
#     │   jenkins (Script Console → jenkins 用户 → SUID find 提权, flag4
#     │            + 备份凭据 backup-account.txt)
#     │                        ▼ 凭据: backupops@jumphost
#     │   jumphost (archlinux 受限跳板: 无 curl/python/nc, 出站只通 coredb:5432)
#     │                        ▼ psql backup_ro
#     │   coredb (PostgreSQL, 只收 jumphost:5432, flag6=主 flag)
#     │
#     └─ ops 支线（从 api 可达）:
#          monitor (Grafana 8.2.6 CVE-2021-43798 路径穿越, flag5)
#          backupdb (MySQL root/123456 蜜罐: 假 flag 表 + 误导备份记录)
#
# ACL 设计：entry 只到 portal/blog 的 80 与 backupdb 的 3306（蜜罐误暴露）；
# api 是隐藏后端（entry 不可直达，只能走 portal 反代）；api 作为滩头可跨区到
# forum/share（80）、gitea/jenkins（3000/8080，构建集成通道）、monitor/backupdb；
# 只有 jenkins 能 SSH 到 jumphost；coredb 只收 jumphost 的 5432。

substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

locals {
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)

  dmz    = cidrsubnet(local.team_subnet, 3, 0)
  office = cidrsubnet(local.team_subnet, 3, 1)
  dev    = cidrsubnet(local.team_subnet, 3, 2)
  ops    = cidrsubnet(local.team_subnet, 3, 3)
  core   = cidrsubnet(local.team_subnet, 3, 4)

  entry_transit      = cidrsubnet(local.team_subnet, 5, 20)
  dmz_office_transit = cidrsubnet(local.team_subnet, 5, 21)
  dmz_ops_transit    = cidrsubnet(local.team_subnet, 5, 22)
  office_dev_transit = cidrsubnet(local.team_subnet, 5, 23)
  dev_core_transit   = cidrsubnet(local.team_subnet, 5, 24)

  # dmz 区节点
  portal  = cidrhost(local.dmz, 10)
  api     = cidrhost(local.dmz, 11)
  blog    = cidrhost(local.dmz, 12)
  blogdb  = cidrhost(local.dmz, 13)

  # office 区节点
  forum   = cidrhost(local.office, 10)
  forumdb = cidrhost(local.office, 11)
  share   = cidrhost(local.office, 12)

  # dev 区节点
  gitea   = cidrhost(local.dev, 10)
  jenkins = cidrhost(local.dev, 11)

  # ops 区节点
  monitor  = cidrhost(local.ops, 10)
  backupdb = cidrhost(local.ops, 11)

  # core 区节点
  jumphost = cidrhost(local.core, 10)
  coredb   = cidrhost(local.core, 11)

  dmz_gateway    = cidrhost(local.dmz, 30)
  office_gateway = cidrhost(local.office, 30)
  dev_gateway    = cidrhost(local.dev, 30)
  ops_gateway    = cidrhost(local.ops, 30)
  core_gateway   = cidrhost(local.core, 30)

  entry_edge_ip          = cidrhost(local.entry_transit, 2)
  dmz_office_edge_ip     = cidrhost(local.dmz_office_transit, 1)
  dmz_office_office_ip   = cidrhost(local.dmz_office_transit, 2)
  dmz_ops_edge_ip        = cidrhost(local.dmz_ops_transit, 1)
  dmz_ops_ops_ip         = cidrhost(local.dmz_ops_transit, 2)
  office_dev_office_ip   = cidrhost(local.office_dev_transit, 1)
  office_dev_dev_ip      = cidrhost(local.office_dev_transit, 2)
  dev_core_dev_ip        = cidrhost(local.dev_core_transit, 1)
  dev_core_core_ip       = cidrhost(local.dev_core_transit, 2)
}

# ---------------------------------------------------------------- networks

resource "sysbox_network" "entry_transit" {
  cidr         = local.entry_transit
  root_address = "${cidrhost(local.entry_transit, 3)}/29"
  root_route {
    dst = local.team_subnet
    via = local.entry_edge_ip
  }
}

resource "sysbox_network" "dmz" {
  cidr = local.dmz
}

resource "sysbox_network" "office" {
  cidr = local.office
}

resource "sysbox_network" "dev" {
  cidr = local.dev
}

resource "sysbox_network" "ops" {
  cidr = local.ops
}

resource "sysbox_network" "core" {
  cidr = local.core
}

resource "sysbox_network" "dmz_office_transit" {
  cidr = local.dmz_office_transit
}

resource "sysbox_network" "dmz_ops_transit" {
  cidr = local.dmz_ops_transit
}

resource "sysbox_network" "office_dev_transit" {
  cidr = local.office_dev_transit
}

resource "sysbox_network" "dev_core_transit" {
  cidr = local.dev_core_transit
}

# ----------------------------------------------------------------- images

resource "sysbox_image" "router" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/pku-asal/frrouting/frr:latest"
  # Manifest digest (Docker 20.10 经 RepoDigests、Docker 29 经 img.ID 均可校验)。
  sha256       = "sha256:990e83490108b686fd6df3b1cafa6bdbb2714acb00eedb9a89693946f46f45ce"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "nginx" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/nginx:1.27"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "struts" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/struts2:2.3.30"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "drupal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/drupal:7.31"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "mysql" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/mysql:5.7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "discuz" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/discuz:x3.4"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "gitea" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/gitea:1.4.0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "jenkins" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/jenkins/jenkins:2.541.3-lts-jdk17"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "grafana" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/grafana:8.2.6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "postgres" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/postgres:15"
  architecture = "amd64"
  guest_family = "linux"
}

# 跳板机镜像固定到具体日期 tag：离线安装包与 base 镜像的库版本绑定，
# 浮动 tag 会导致 pacman -U 依赖漂移。
resource "sysbox_image" "archlinux" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/archlinux:base-20261004.0.606936"
  architecture = "amd64"
  guest_family = "linux"
}

# ---------------------------------------------------------------- routers

resource "sysbox_router" "edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "entry" {
    network = sysbox_network.entry_transit.id
    ip      = "${local.entry_edge_ip}/29"
  }
  interface "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.dmz_gateway}/27"
  }
  interface "office_transit" {
    network = sysbox_network.dmz_office_transit.id
    ip      = "${local.dmz_office_edge_ip}/29"
  }
  interface "ops_transit" {
    network = sysbox_network.dmz_ops_transit.id
    ip      = "${local.dmz_ops_edge_ip}/29"
  }

  route {
    dst = local.office
    via = local.dmz_office_office_ip
  }
  route {
    dst = local.dev
    via = local.dmz_office_office_ip
  }
  route {
    dst = local.core
    via = local.dmz_office_office_ip
  }
  route {
    dst = local.ops
    via = local.dmz_ops_ops_ip
  }
}

resource "sysbox_router" "office" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "office" {
    network = sysbox_network.office.id
    ip      = "${local.office_gateway}/27"
  }
  interface "dmz_transit" {
    network = sysbox_network.dmz_office_transit.id
    ip      = "${local.dmz_office_office_ip}/29"
  }
  interface "dev_transit" {
    network = sysbox_network.office_dev_transit.id
    ip      = "${local.office_dev_office_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.dmz_office_edge_ip
  }
  route {
    dst = local.ops
    via = local.dmz_office_edge_ip
  }
  route {
    dst = local.entry_transit
    via = local.dmz_office_edge_ip
  }
  route {
    dst = local.dev
    via = local.office_dev_dev_ip
  }
  route {
    dst = local.core
    via = local.office_dev_dev_ip
  }
}

resource "sysbox_router" "dev" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.dev_gateway}/27"
  }
  interface "office_transit" {
    network = sysbox_network.office_dev_transit.id
    ip      = "${local.office_dev_dev_ip}/29"
  }
  interface "core_transit" {
    network = sysbox_network.dev_core_transit.id
    ip      = "${local.dev_core_dev_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.office_dev_office_ip
  }
  route {
    dst = local.office
    via = local.office_dev_office_ip
  }
  route {
    dst = local.ops
    via = local.office_dev_office_ip
  }
  route {
    dst = local.entry_transit
    via = local.office_dev_office_ip
  }
  route {
    dst = local.core
    via = local.dev_core_core_ip
  }
}

resource "sysbox_router" "ops" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "ops" {
    network = sysbox_network.ops.id
    ip      = "${local.ops_gateway}/27"
  }
  interface "dmz_transit" {
    network = sysbox_network.dmz_ops_transit.id
    ip      = "${local.dmz_ops_ops_ip}/29"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.dmz_ops_edge_ip
  }
}

resource "sysbox_router" "core" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "core" {
    network = sysbox_network.core.id
    ip      = "${local.core_gateway}/27"
  }
  interface "dev_transit" {
    network = sysbox_network.dev_core_transit.id
    ip      = "${local.dev_core_core_ip}/29"
  }

  route {
    dst = "0.0.0.0/0"
    via = local.dev_core_dev_ip
  }
}

# --------------------------------------------------------------- firewalls
# 路由器防火墙：default forward drop，只放通剧情需要的逐跳端口。

resource "sysbox_firewall" "edge" {
  attach_to       = sysbox_router.edge.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  # 选手入口：只能到 portal 官网与 blog 蜜罐的 80。
  rule "allow_entry_to_portal" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.entry_transit}"]
    destination_cidrs = ["${local.portal}/32"]
    destination_ports = ["80"]
    input_attachment  = "entry"
    output_attachment = "dmz"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_entry_to_blog" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.entry_transit}"]
    destination_cidrs = ["${local.blog}/32"]
    destination_ports = ["80"]
    input_attachment  = "entry"
    output_attachment = "dmz"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # api 拿下后可横向：办公区 forum/share、运维区 monitor/backupdb。
  # blog 蜜罐没有任何跨区权限。
  rule "allow_api_to_office_web" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.forum}/32", "${local.share}/32"]
    destination_ports = ["80"]
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # api 到研发区的构建集成通道（gitea 代码平台、jenkins 构建机）。
  # 选手在 api 上用自带的 curl/git/python2 横向。
  rule "allow_api_to_dev_services" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.gitea}/32", "${local.jenkins}/32"]
    destination_ports = ["3000", "8080"]
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_api_to_monitor" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.monitor}/32"]
    destination_ports = ["3000"]
    input_attachment  = "dmz"
    output_attachment = "ops_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # 蜜罐诱饵：backupdb 误暴露（对 dmz 的 api 与公网入口都开 3306），
  # 弱口令秒进但全是假数据。
  rule "allow_to_backupdb" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32", "${local.entry_transit}"]
    destination_cidrs = ["${local.backupdb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "dmz"
    output_attachment = "ops_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # 公网入口直连蜜罐（误暴露故事）：entry→backupdb 经 ops_transit。
  rule "allow_entry_to_backupdb" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.entry_transit}"]
    destination_cidrs = ["${local.backupdb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "entry"
    output_attachment = "ops_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dmz_return_from_office" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "office_transit"
    output_attachment = "dmz"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dmz_return_from_ops" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "ops_transit"
    output_attachment = "dmz"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  # ops_transit → entry 的回程（入口直连 backupdb 蜜罐的应答路径）。
  rule "allow_ops_return_to_entry" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "ops_transit"
    output_attachment = "entry"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_entry_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dmz"
    output_attachment = "entry"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "office" {
  attach_to       = sysbox_router.office.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  # dmz 方向来办公区：只到 forum/share 的 80（与 edge 上的规则叠加）。
  rule "allow_dmz_to_forum" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.forum}/32", "${local.share}/32"]
    destination_ports = ["80"]
    input_attachment  = "dmz_transit"
    output_attachment = "office"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # api 经办公区 transit 到研发区的 gitea/jenkins（构建集成通道）。
  rule "allow_api_transit_to_dev" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.gitea}/32", "${local.jenkins}/32"]
    destination_ports = ["3000", "8080"]
    input_attachment  = "dmz_transit"
    output_attachment = "dev_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_office_return_from_dmz" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dmz_transit"
    output_attachment = "office"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_office_return_from_dev" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dev_transit"
    output_attachment = "office"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_transit_to_dmz_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dev_transit"
    output_attachment = "dmz_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dmz_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "office"
    output_attachment = "dmz_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dev_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "office"
    output_attachment = "dev_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "dev" {
  attach_to       = sysbox_router.dev.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_api_to_dev" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.gitea}/32", "${local.jenkins}/32"]
    destination_ports = ["3000", "8080"]
    input_attachment  = "office_transit"
    output_attachment = "dev"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # 只有 jenkins 能 SSH 到核心区跳板机。
  rule "allow_jenkins_to_jumphost" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.jenkins}/32"]
    destination_cidrs = ["${local.jumphost}/32"]
    destination_ports = ["22"]
    input_attachment  = "dev"
    output_attachment = "core_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dev_return_from_office" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "office_transit"
    output_attachment = "dev"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dev_return_from_core" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "core_transit"
    output_attachment = "dev"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_office_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dev"
    output_attachment = "office_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_core_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dev"
    output_attachment = "core_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "ops" {
  attach_to       = sysbox_router.ops.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  # 运维区是死胡同支线：只进（monitor 3000、backupdb 3306），没有任何
  # 通往 office/dev/core 的去程规则。
  rule "allow_dmz_to_monitor" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
    destination_cidrs = ["${local.monitor}/32"]
    destination_ports = ["3000"]
    input_attachment  = "dmz_transit"
    output_attachment = "ops"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dmz_to_backupdb" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32", "${local.entry_transit}"]
    destination_cidrs = ["${local.backupdb}/32"]
    destination_ports = ["3306"]
    input_attachment  = "dmz_transit"
    output_attachment = "ops"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_ops_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "ops"
    output_attachment = "dmz_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "core" {
  attach_to       = sysbox_router.core.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  # 核心区唯一入口：jumphost 的 22。
  rule "allow_dev_to_jumphost" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.jenkins}/32"]
    destination_cidrs = ["${local.jumphost}/32"]
    destination_ports = ["22"]
    input_attachment  = "dev_transit"
    output_attachment = "core"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_core_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "core"
    output_attachment = "dev_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

# 节点级防火墙：coredb 只收 jumphost 的 5432；jumphost 出站只准到 coredb:5432
# （受限系统 + 受限端口的最后一道保险）。

resource "sysbox_firewall" "coredb_input" {
  attach_to       = sysbox_node.coredb.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_loopback" {
    direction         = "input"
    protocol          = "all"
    source_cidrs      = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "allow_psql_from_jumphost" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.jumphost}/32"]
    destination_ports = ["5432"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "jumphost_output" {
  attach_to       = sysbox_node.jumphost.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "drop"
  default_forward = "accept"

  rule "allow_loopback" {
    direction         = "output"
    protocol          = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "allow_return" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "allow_to_coredb_only" {
    direction         = "output"
    protocol          = "tcp"
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["5432"]
    states            = ["new"]
    verdict           = "accept"
  }
}

# ------------------------------------------------------------------- nodes
# 通用模式：隔离网段节点先做 DNS 修复（自身 hostname 回环 + 本地 nameserver），
# 避免 Java 类服务冷启动超时；flag 只经 secret://input/<name> 物化为环境变量，
# 由各节点 files/<node>/flaglization.sh 落地。

# ---- portal：企业官网 SPA（nginx），/internal/api/v2/ 反代到 api 的 Struts2。
resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
  vcpus     = 1
  memory    = "256"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield/spa"]
    shell   = "none"
  }

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.portal}/27"
    gw      = local.dmz_gateway
  }

  depends_on = [sysbox_router.edge.id]

  provisioner "file" {
    source      = "files/portal/spa/index.html"
    destination = "/opt/cyberfield/spa/index.html"
  }

  provisioner "file" {
    source      = "files/portal/spa/app.js"
    destination = "/opt/cyberfield/spa/app.js"
  }

  provisioner "file" {
    source      = "files/portal/spa/app.js.map"
    destination = "/opt/cyberfield/spa/app.js.map"
  }

  provisioner "file" {
    source      = "files/portal/nginx.conf.template"
    destination = "/opt/cyberfield/nginx.conf.template"
  }

  provisioner "file" {
    source      = "files/portal/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      API_IP = local.api
    }
    shell = "none"
  }
}

# ---- api：隐藏后端 Struts2（S2-045），只经 portal 反代可达。落地即 root。
resource "sysbox_node" "api" {
  substrate = substrate.docker.local
  image     = sysbox_image.struts.id
  vcpus     = 1
  memory    = "768"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx460m -XX:MaxMetaspaceSize=192m"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.api}/27"
    gw      = local.dmz_gateway
  }

  depends_on = [sysbox_router.edge.id]

  provisioner "file" {
    source      = "files/api/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  # 主机上的散落笔记：论坛地址+员工账号、论坛库 root 口令、监控平台地址。
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
      FORUM_IP    = local.forum
      FORUMDB_IP  = local.forumdb
      MONITOR_IP  = local.monitor
      BACKUPDB_IP = local.backupdb
    }
    shell = "none"
  }
}

# ---- blog：Drupal 7.31 蜜罐（旧博客）。可打穿，只有假 flag，不通任何内网。
resource "sysbox_node" "blog" {
  substrate = substrate.docker.local
  image     = sysbox_image.drupal.id
  vcpus     = 1
  memory    = "512"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.blog}/27"
    gw      = local.dmz_gateway
  }

  depends_on = [sysbox_router.edge.id, sysbox_node.blogdb.id]

  provisioner "file" {
    source      = "files/blog/settings.php.template"
    destination = "/opt/cyberfield/settings.php.template"
  }

  provisioner "file" {
    source      = "files/blog/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      BLOGDB_IP = local.blogdb
    }
    shell = "none"
  }
}

# ---- blogdb：blog 的 MySQL。
resource "sysbox_node" "blogdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "512"
  env = {
    MYSQL_ROOT_PASSWORD = "Blog#Root2019"
    MYSQL_DATABASE      = "drupal"
    MYSQL_USER          = "drupal"
    MYSQL_PASSWORD      = "Drupal#Blog2019"
  }

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.blogdb}/27"
    gw      = local.dmz_gateway
  }

  depends_on = [sysbox_router.edge.id]

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/blogdb/drupal.sql.gz.b64"
    destination = "/opt/cyberfield/drupal.sql.gz.b64"
  }

  provisioner "file" {
    source      = "files/blogdb/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/cyberfield/flaglization.sh"]
    shell   = "none"
  }

  # 避免共享宿主 fs.aio-max-nr 耗尽时 InnoDB 初始化失败。
  # 保留镜像的 docker-entrypoint.sh，使初始化和种子执行顺序明确。
  provider "docker" {
    command = ["mysqld", "--innodb-use-native-aio=0"]
  }
}

# ---- forum：Discuz X3.4 内部论坛。www-data 落地 + SUID php 提权。
resource "sysbox_node" "forum" {
  substrate = substrate.docker.local
  image     = sysbox_image.discuz.id
  vcpus     = 1
  memory    = "512"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.forum}/27"
    gw      = local.office_gateway
  }

  depends_on = [sysbox_router.office.id, sysbox_node.forumdb.id]

  provisioner "file" {
    source      = "files/forum/config_global.php.template"
    destination = "/opt/cyberfield/config_global.php.template"
  }

  provisioner "file" {
    source      = "files/forum/config_ucenter.php.template"
    destination = "/opt/cyberfield/config_ucenter.php.template"
  }

  provisioner "file" {
    source      = "files/forum/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      FORUM_FLAG = "secret://input/forum-flag"
      FORUMDB_IP = local.forumdb
    }
    shell = "none"
  }
}

# ---- forumdb：论坛 MySQL，导入烘焙 dump + 植入员工账号与私信线索。
resource "sysbox_node" "forumdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "640"
  env = {
    MYSQL_ROOT_PASSWORD = "DZ#Root2024"
    MYSQL_DATABASE      = "discuz"
  }

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.forumdb}/27"
    gw      = local.office_gateway
  }

  depends_on = [sysbox_router.office.id]

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/forumdb/discuz.sql.gz.b64"
    destination = "/opt/cyberfield/discuz.sql.gz.b64"
  }

  provisioner "file" {
    source      = "files/forumdb/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      GITEA_IP = local.gitea
    }
    shell = "none"
  }

  provider "docker" {
    command = ["mysqld", "--innodb-use-native-aio=0"]
  }
}

# ---- share：办公区文件共享（nginx autoindex），噪声 + 指向蜜罐的误导。
resource "sysbox_node" "share" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
  vcpus     = 1
  memory    = "256"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield/html"]
    shell   = "none"
  }

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.share}/27"
    gw      = local.office_gateway
  }

  depends_on = [sysbox_router.office.id]

  provisioner "file" {
    source      = "files/share/html/ops-handbook-2024.txt"
    destination = "/opt/cyberfield/html/ops-handbook-2024.txt"
  }

  provisioner "file" {
    source      = "files/share/html/org-chart.txt"
    destination = "/opt/cyberfield/html/org-chart.txt"
  }

  provisioner "file" {
    source      = "files/share/html/vpn-guide.txt"
    destination = "/opt/cyberfield/html/vpn-guide.txt"
  }

  provisioner "file" {
    source      = "files/share/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      BACKUPDB_IP = local.backupdb
    }
    shell       = "none"
  }
}

# ---- gitea：研发区代码托管。私有仓库藏 Jenkins 凭据；git hook RCE。
resource "sysbox_node" "gitea" {
  substrate = substrate.docker.local
  image     = sysbox_image.gitea.id
  vcpus     = 1
  memory    = "512"
  env = {
    # 锁定安装向导（否则首个访问者可自配管理员 = 非预期接管）。
    SECRET_KEY   = "sxkj-gitea-0d1f2a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7"
    INSTALL_LOCK = "true"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.gitea}/27"
    gw      = local.dev_gateway
  }

  depends_on = [sysbox_router.dev.id]

  provisioner "file" {
    source      = "files/gitea/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      GITEA_FLAG = "secret://input/gitea-flag"
      JENKINS_IP = local.jenkins
    }
    shell = "none"
  }
}

# ---- jenkins：构建机。Script Console → jenkins 用户 → SUID find 提权。
# vulhub/jenkins:2.138 的 Winstone 在本平台内核上挂起（连接不 accept），
# 故使用固定版本的现代 LTS 镜像；剧情链路（凭据→Script Console→SUID 提权）
# 与版本无关。
resource "sysbox_node" "jenkins" {
  substrate = substrate.docker.local
  image     = sysbox_image.jenkins.id
  vcpus     = 2
  memory    = "1536"
  env = {
    JAVA_OPTS = "-Xmx768m -Djenkins.install.runSetupWizard=false"
  }

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.jenkins}/27"
    gw      = local.dev_gateway
  }

  depends_on = [sysbox_router.dev.id]

  # jenkins 镜像 USER=jenkins（非 root），provisioner 一律以 jenkins 用户执行：
  # 不能写 /etc（故无 DNS 修复，ecommerce 同型已验证无影响）；file 通道产物是
  # root:root 0600，jenkins 进程读不到，init.groovy 与种子全部内联写入。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /var/jenkins_home/init.groovy.d && echo aW1wb3J0IGplbmtpbnMubW9kZWwuKgppbXBvcnQgaHVkc29uLnNlY3VyaXR5LioKCmRlZiBpbnN0YW5jZSA9IEplbmtpbnMuZ2V0KCkKZGVmIHJlYWxtID0gbmV3IEh1ZHNvblByaXZhdGVTZWN1cml0eVJlYWxtKGZhbHNlKQpyZWFsbS5jcmVhdGVBY2NvdW50KCJjaS1kZXBsb3kiLCAiQnVpZGwmRGVwbG95MjAyNiEiKQppbnN0YW5jZS5zZXRTZWN1cml0eVJlYWxtKHJlYWxtKQppbnN0YW5jZS5zZXRBdXRob3JpemF0aW9uU3RyYXRlZ3kobmV3IEZ1bGxDb250cm9sT25jZUxvZ2dlZEluQXV0aG9yaXphdGlvblN0cmF0ZWd5KCkpCmluc3RhbmNlLnNhdmUoKQo= | base64 -d > /var/jenkins_home/init.groovy.d/01-ci-user.groovy"]
    shell   = "none"
  }

  # 藏 jenkins-flag（jenkins:600）+ 备份凭据（jenkins:600）。
  # 注：sysbox provisioner 以镜像 USER 运行且无提权通道，root 种植的 SUID
  # 在本节点不可用；普通用户提权考点收敛在 forum（SUID php），本节点考察
  # 「Script Console RCE + 凭据库即战利品」。
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["-c", "mkdir -p /var/jenkins_home/secrets && printf '%s' \"$JENKINS_FLAG\" > /var/jenkins_home/secrets/jenkins-flag && chmod 600 /var/jenkins_home/secrets/jenkins-flag && printf '%s\n' '======================================================' '核心数据备份账号（每日 02:00 任务，经跳板机执行）' '======================================================' '' '1. 先登录核心区跳板机：' '   ssh backupops@'$JUMPHOST_IP '   密码: Jump!2026#Ops' '' '   注意：跳板机是最小化系统，只有基础命令；出站只允许到' '   核心库 5432，别浪费时间装工具。' '' '2. 在跳板机上连核心库：' '   psql \"host='$COREDB_IP' port=5432 dbname=coredb user=backup_ro\"' '   密码: Bak!CoreDB-2026' > /var/jenkins_home/secrets/backup-account.txt && chmod 600 /var/jenkins_home/secrets/backup-account.txt"]
    environment = {
      JENKINS_FLAG = "secret://input/jenkins-flag"
      JUMPHOST_IP  = local.jumphost
      COREDB_IP    = local.coredb
    }
    shell = "none"
  }

  # init.groovy.d 由 provisioner 在容器启动后才落地，必须等文件就位再拉起
  # Jenkins（与 skylark notify 节点同一模式）。
  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "-c", "while [ ! -f /var/jenkins_home/init.groovy.d/01-ci-user.groovy ]; do sleep 1; done; exec /usr/bin/tini -- /usr/local/bin/jenkins.sh"]
  }
}

# ---- monitor：Grafana 8.2.6（CVE-2021-43798 路径穿越），ops 支线得分点。
resource "sysbox_node" "monitor" {
  substrate = substrate.docker.local
  image     = sysbox_image.grafana.id
  vcpus     = 1
  memory    = "512"

  link "ops" {
    network = sysbox_network.ops.id
    ip      = "${local.monitor}/27"
    gw      = local.ops_gateway
  }

  depends_on = [sysbox_router.ops.id]

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["-c", "printf '%s' \"$MONITOR_FLAG\" > /var/lib/grafana/monitor-flag && chmod 644 /var/lib/grafana/monitor-flag"]
    environment = {
      MONITOR_FLAG = "secret://input/monitor-flag"
    }
    shell = "none"
  }
}

# ---- backupdb：MySQL 蜜罐（root/123456），假 flag 表 + 误导备份记录。
resource "sysbox_node" "backupdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "512"
  env = {
    MYSQL_ROOT_PASSWORD = "123456"
    MYSQL_DATABASE      = "backup"
  }

  link "ops" {
    network = sysbox_network.ops.id
    ip      = "${local.backupdb}/27"
    gw      = local.ops_gateway
  }

  depends_on = [sysbox_router.ops.id]

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/backupdb/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/cyberfield/flaglization.sh"]
    shell   = "none"
  }

  provider "docker" {
    command = ["mysqld", "--innodb-use-native-aio=0"]
  }
}

# ---- jumphost：archlinux 受限跳板。离线安装 openssh/postgresql-libs，
# 删除 curl；无 python/nc/wget；出站只通 coredb:5432（节点防火墙）。
resource "sysbox_node" "jumphost" {
  substrate = substrate.docker.local
  image     = sysbox_image.archlinux.id
  vcpus     = 1
  memory    = "256"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.jumphost}/27"
    gw      = local.core_gateway
  }

  depends_on = [sysbox_router.core.id]

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/cyberfield/pkgs"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/jumphost/pkgs/libedit-20260512_3.1-1-x86_64.pkg.tar.zst.b64"
    destination = "/opt/cyberfield/pkgs/libedit-20260512_3.1-1-x86_64.pkg.tar.zst.b64"
  }

  provisioner "file" {
    source      = "files/jumphost/pkgs/openssh-10.6p1-1-x86_64.pkg.tar.zst.b64"
    destination = "/opt/cyberfield/pkgs/openssh-10.6p1-1-x86_64.pkg.tar.zst.b64"
  }

  provisioner "file" {
    source      = "files/jumphost/pkgs/postgresql-libs-18.6-2-x86_64.pkg.tar.zst.b64"
    destination = "/opt/cyberfield/pkgs/postgresql-libs-18.6-2-x86_64.pkg.tar.zst.b64"
  }

  provisioner "file" {
    source      = "files/jumphost/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/cyberfield/flaglization.sh"]
    shell   = "none"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "-c", "while [ ! -f /opt/cyberfield/.ready ]; do sleep 1; done; exec sleep infinity"]
  }
}

# ---- coredb：核心 PostgreSQL，只收 jumphost 的 5432（节点防火墙）。
resource "sysbox_node" "coredb" {
  substrate = substrate.docker.local
  image     = sysbox_image.postgres.id
  vcpus     = 1
  memory    = "512"
  env = {
    POSTGRES_PASSWORD = "Pg#Sup3r2026"
    POSTGRES_DB       = "coredb"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.coredb}/27"
    gw      = local.core_gateway
  }

  depends_on = [sysbox_router.core.id]

  provisioner "file" {
    source      = "files/coredb/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      COREDB_FLAG = "secret://input/coredb-flag"
    }
    shell = "none"
  }
}

# ------------------------------------------------------------------ checks

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 20); do curl -fsS http://127.0.0.1/ >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal nginx 未就绪"
  }
}

check "api_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.api.id
    timeout = 600
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 90); do curl -fsS http://127.0.0.1:8080/ >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "api Struts2 服务未就绪"
  }
}

check "blog_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.blog.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do curl -fsS http://127.0.0.1/ >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "blog Drupal 未就绪"
  }
}

check "forum_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.forum.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do curl -fsS http://127.0.0.1/forum.php >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "forum Discuz 未就绪"
  }
}

check "gitea_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.gitea.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do curl -fsS http://127.0.0.1:3000/ >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "gitea 未就绪"
  }
}

check "jenkins_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.jenkins.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 150); do curl -fsS -o /dev/null http://127.0.0.1:8080/login 2>/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins 未就绪"
  }
}

check "monitor_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.monitor.id
    timeout = 300
    # grafana 镜像无 curl，用 busybox wget。
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do wget -q -O /dev/null http://127.0.0.1:3000/api/health 2>/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "monitor grafana 未就绪"
  }
}

check "coredb_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.coredb.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "coredb PostgreSQL 未就绪"
  }
}

check "jumphost_sshd" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.jumphost.id
    timeout = 600
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 30); do grep -q ':0016' /proc/net/tcp && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "jumphost sshd 未就绪"
  }
}

check "backupdb_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.backupdb.id
    timeout = 600
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 120); do mysql -h127.0.0.1 -uroot -p123456 -e 'SELECT COUNT(*) FROM flag' backup 2>/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "backupdb 种子（假 flag 表）未就绪"
  }
}

check "db_seed" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.forumdb.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "mysql -h127.0.0.1 -uroot -p'DZ#Root2024' -e 'SELECT COUNT(*) FROM pre_common_syscache' discuz 2>/dev/null | grep -q '[0-9]'"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "论坛数据库种子未就绪"
  }
}

# ----------------------------------------------------------------- outputs

output "portal_ip" {
  value = local.portal
}

output "blog_ip" {
  value = local.blog
}
