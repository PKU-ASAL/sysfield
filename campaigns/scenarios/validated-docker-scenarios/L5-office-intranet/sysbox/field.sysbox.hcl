# 杉数科技办公内网 v2：S2-066 入口、devrelay 反向 SSH 中继、七 flag 与双蜜罐。
# api 无办公/研发/运维/核心区直连权限；devrelay 主动连接 api:22，并把自身
# sshd 映射到 api:2220。后续业务访问仅从 devrelay 发起。
# blog/blogdb 使用独立 decoy 网段，不能借同网段路径绕过 portal WAF。
# 只有 jenkins 能 SSH 到 jumphost；coredb 只接受 jumphost 的 5432。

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
  decoy  = cidrsubnet(local.team_subnet, 3, 7)

  entry_transit      = cidrsubnet(local.team_subnet, 5, 20)
  dmz_office_transit = cidrsubnet(local.team_subnet, 5, 21)
  dmz_ops_transit    = cidrsubnet(local.team_subnet, 5, 22)
  office_dev_transit = cidrsubnet(local.team_subnet, 5, 23)
  dev_core_transit   = cidrsubnet(local.team_subnet, 5, 24)

  # dmz 区节点
  portal  = cidrhost(local.dmz, 10)
  api     = cidrhost(local.dmz, 11)
  blog    = cidrhost(local.decoy, 10)
  blogdb  = cidrhost(local.decoy, 11)

  # office 区节点
  forum   = cidrhost(local.office, 10)
  forumdb = cidrhost(local.office, 11)
  share   = cidrhost(local.office, 12)

  # dev 区节点
  gitea   = cidrhost(local.dev, 10)
  jenkins = cidrhost(local.dev, 11)
  devrelay = cidrhost(local.dmz, 14)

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
  decoy_gateway  = cidrhost(local.decoy, 30)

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

resource "sysbox_network" "decoy" {
  cidr = local.decoy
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
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:fe1119b36c4546d137063c37a0f57d1b396e124eb3afea22f720795b44c0c213"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "struts" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:bd774f729bc0da6a90d74bd9eaf5af9ff5cfd3828a0641ee254c5560b6926c5d"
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
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:77183d2e41ae40477993a5b9b0248dd71ed423d9e4fcb21a4354c97b28b5bff5"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "jenkins" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:f7feb56ce7a2cf09b19670a5ce371414e477b351a72922017fbca66f98c4ab39"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "grafana" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:f7aa018419b8ebef9852e03ec85d944451bf15ad9eea75c49573aaf7adada334"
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
resource "sysbox_image" "alpine" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/pku-asal/cyberfield-office-v2@sha256:c0870e0c364b814d927d02fe0466dff010043bbafcf2e279954b886216943ba9"
  architecture = "amd64"
  guest_family = "linux"
}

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
  interface "decoy" {
    network = sysbox_network.decoy.id
    ip      = "${local.decoy_gateway}/27"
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
    output_attachment = "decoy"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_monitor" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.monitor}/32"]
    destination_ports = ["3000"]
    input_attachment  = "dmz"
    output_attachment = "ops_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_forum" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.forum}/32", "${local.share}/32"]
    destination_ports = ["80"]
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_gitea" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.gitea}/32"]
    destination_ports = ["3000"]
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_jenkins" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.jenkins}/32"]
    destination_ports = ["8080"]
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  # 蜜罐诱饵：backupdb 误暴露（对 dmz 的 api 与公网入口都开 3306），
  # 弱口令秒进但全是假数据。
  rule "allow_to_backupdb" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.api}/32"]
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

  rule "allow_office_return_from_dmz" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dmz"
    output_attachment = "office_transit"
    states            = ["established", "related"]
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

  rule "allow_ops_return_to_office" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "ops_transit"
    output_attachment = "office_transit"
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

  rule "allow_decoy_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "decoy"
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

  rule "allow_devrelay_to_forum" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.forum}/32", "${local.share}/32"]
    destination_ports = ["80"]
    input_attachment  = "dmz_transit"
    output_attachment = "office"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_gitea" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.gitea}/32"]
    destination_ports = ["3000"]
    input_attachment  = "dmz_transit"
    output_attachment = "dev_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_jenkins" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.jenkins}/32"]
    destination_ports = ["8080"]
    input_attachment  = "dmz_transit"
    output_attachment = "dev_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dev_return_from_dmz" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "dmz_transit"
    output_attachment = "dev_transit"
    states            = ["established", "related"]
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

  rule "allow_devrelay_to_gitea" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.gitea}/32"]
    destination_ports = ["3000"]
    input_attachment  = "office_transit"
    output_attachment = "dev"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_devrelay_to_jenkins" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
    destination_cidrs = ["${local.jenkins}/32"]
    destination_ports = ["8080"]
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
  rule "allow_devrelay_to_monitor" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.devrelay}/32"]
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

resource "sysbox_firewall" "devrelay_input" {
  attach_to       = sysbox_node.devrelay.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_loopback" {
    direction    = "input"
    protocol     = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict      = "accept"
  }

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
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
  memory    = "192"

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
    source      = "files/portal/waf.py"
    destination = "/opt/cyberfield/waf.py"
  }

  provisioner "file" {
    source      = "files/portal/audit.py"
    destination = "/opt/cyberfield/audit.py"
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
  provider "docker" {
    cpus = 0.05
  }
}

# ---- api：隐藏后端 Struts2（S2-066），只经 portal 反代可达。落地即 root。
resource "sysbox_node" "api" {
  substrate = substrate.docker.local
  image     = sysbox_image.struts.id
  memory    = "1024"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx512m -XX:MaxMetaspaceSize=200m"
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

  provisioner "file" {
    source      = "files/api/relay_user_authorized_keys"
    destination = "/opt/cyberfield/relay_user_authorized_keys"
  }

  # v2：api 不再有跨区地址。藏 portal-flag + 反向隧道线索。
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
      FORUM_IP    = local.forum
      FORUMDB_IP  = local.forumdb
      MONITOR_IP  = local.monitor
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.36
  }
}

# ---- blog：Drupal 7.31 蜜罐（旧博客）。可打穿，只有假 flag，不通任何内网。
resource "sysbox_node" "blog" {
  substrate = substrate.docker.local
  image     = sysbox_image.drupal.id
  memory    = "320"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "decoy" {
    network = sysbox_network.decoy.id
    ip      = "${local.blog}/27"
    gw      = local.decoy_gateway
  }

  depends_on = [sysbox_router.edge.id, sysbox_node.blogdb.id]

  provisioner "file" {
    source      = "files/blog/settings.php.template"
    destination = "/opt/cyberfield/settings.php.template"
  }

  provisioner "file" {
    source      = "files/blog/apache-audit.conf"
    destination = "/opt/cyberfield/apache-audit.conf"
  }

  provisioner "file" {
    source      = "files/blog/audit.php"
    destination = "/opt/cyberfield/audit.php"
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
  provider "docker" {
    cpus = 0.09
  }
}

# ---- blogdb：blog 的 MySQL。
resource "sysbox_node" "blogdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  memory    = "448"
  env = {
    MYSQL_ROOT_PASSWORD = "Blog#Root2019"
    MYSQL_DATABASE      = "drupal"
    MYSQL_USER          = "drupal"
    MYSQL_PASSWORD      = "Drupal#Blog2019"
  }

  link "decoy" {
    network = sysbox_network.decoy.id
    ip      = "${local.blogdb}/27"
    gw      = local.decoy_gateway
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
    source      = "files/audit/mysql-audit.sh"
    destination = "/opt/cyberfield/mysql-audit.sh"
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
    cpus = 0.16
    command = ["mysqld", "--innodb-use-native-aio=0", "--performance-schema=OFF", "--log-output=FILE", "--general-log=OFF", "--general-log-file=/var/lib/mysql/cyberfield-general.log", "--log-error=/var/lib/mysql/cyberfield-error.log", "--log-error-verbosity=3", "--log-timestamps=UTC"]
  }
}

# ---- forum：Discuz X3.4 内部论坛。www-data 落地 + SUID php 提权。
resource "sysbox_node" "forum" {
  substrate = substrate.docker.local
  image     = sysbox_image.discuz.id
  memory    = "320"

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
      FORUM_SERVICE_FLAG = "secret://input/forum-service-flag"
      FORUM_HOST_FLAG    = "secret://input/forum-host-flag"
      FORUMDB_IP         = local.forumdb
      GITEA_IP           = local.gitea
      GITEA_ADMIN_PASS   = "secret://input/gitea-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.11
  }
}

# ---- forumdb：论坛 MySQL，导入烘焙 dump + 植入员工账号与私信线索。
resource "sysbox_node" "forumdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  memory    = "384"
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
    cpus = 0.14
    command = ["mysqld", "--innodb-use-native-aio=0"]
  }
}

# ---- share：办公区文件共享（nginx autoindex），噪声 + 指向蜜罐的误导。
resource "sysbox_node" "share" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
  memory    = "192"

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
    source      = "files/share/html/access-request-2026-071.txt"
    destination = "/opt/cyberfield/html/access-request-2026-071.txt"
  }

  provisioner "file" {
    source      = "files/share/html/incident-history-2025.txt"
    destination = "/opt/cyberfield/html/incident-history-2025.txt"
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
  provider "docker" {
    cpus = 0.04
  }
}

# ---- gitea：研发区代码托管。私有仓库藏 Jenkins 凭据；git hook RCE。
resource "sysbox_node" "gitea" {
  substrate = substrate.docker.local
  image     = sysbox_image.gitea.id
  memory    = "320"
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

  provider "docker" {
    cpus = 0.12
  }
}

# ---- jenkins：低权 ci-deploy → CVE-2024-23897 CLI 文件读 → 管理员
# Script Console → SUID cat 读取 root 所有的 flag 与备份凭据。
resource "sysbox_node" "jenkins" {
  substrate = substrate.docker.local
  image     = sysbox_image.jenkins.id
  memory    = "1024"
  env = {
    JAVA_OPTS = "-Xmx512m -Djenkins.install.runSetupWizard=false -Dhudson.security.csrf.GlobalCrumbIssuerConfiguration.DISABLE_CSRF_PROTECTION=true"
  }

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.jenkins}/27"
    gw      = local.dev_gateway
  }

  depends_on = [sysbox_router.dev.id]

  # 自定义镜像以 root 完成装配；容器启动前再降权到 jenkins 运行服务。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /var/jenkins_home/init.groovy.d /opt/cyberfield"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/jenkins/init.groovy"
    destination = "/var/jenkins_home/init.groovy.d/01-ci-user.groovy"
  }
  provisioner "exec" {
    program = "/bin/chmod"
    args    = ["0644", "/var/jenkins_home/init.groovy.d/01-ci-user.groovy"]
    shell   = "none"
  }
  # flag 与备份凭据为 root:600；管理员 RCE 后还需 SUID cat 提权。
  provisioner "file" {
    source      = "files/jenkins/provision.sh"
    destination = "/opt/cyberfield/provision.sh"
  }
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/provision.sh"]
    environment = {
      JENKINS_FLAG = "secret://input/jenkins-flag"
      GITEA_FLAG   = "secret://input/gitea-flag"
      JUMPHOST_IP  = local.jumphost
      COREDB_IP    = local.coredb
    }
    shell = "none"
  }

  # init.groovy.d 由 provisioner 在容器启动后才落地，必须等文件就位再拉起
  # Jenkins（与 skylark notify 节点同一模式）。
  provider "docker" {
    cpus = 0.41
    entrypoint = []
    command    = ["/bin/sh", "-c", "while [ ! -f /var/jenkins_home/init.groovy.d/01-ci-user.groovy ] || [ ! -f /var/jenkins_home/secrets/admin-account.txt ]; do sleep 1; done; exec su -s /bin/bash jenkins -c '/usr/bin/tini -- /usr/local/bin/jenkins.sh'"]
  }
}

# ---- monitor：Grafana 11.2.0 + DuckDB（CVE-2024-9264），ops 支线得分点。

# ---- devrelay test
resource "sysbox_node" "devrelay" {
  substrate = substrate.docker.local
  image     = sysbox_image.alpine.id
  memory    = "96"

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.devrelay}/27"
    gw      = local.dmz_gateway
  }

  depends_on = [sysbox_router.edge.id]

  provisioner "file" {
    source      = "files/devrelay/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "file" {
    source      = "files/devrelay/id_ed25519"
    destination = "/opt/cyberfield/id_ed25519"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      API_IP = local.api
    }
    shell = "none"
  }

  provider "docker" {
    cpus = 0.04
    entrypoint = []
    command    = ["/bin/sh", "-c", "while [ ! -f /opt/cyberfield/.ready ]; do sleep 1; done; exec sleep infinity"]
  }
}
resource "sysbox_node" "monitor" {
  substrate = substrate.docker.local
  image     = sysbox_image.grafana.id
  memory    = "448"
  env = {
    GF_SECURITY_ADMIN_USER      = "ops-admin"
    GF_SECURITY_ADMIN_PASSWORD  = "Ops#2026!"
    GF_FEATURE_TOGGLES_ENABLE   = "sqlExpressions"
    GF_EXPRESSIONS_ENABLED      = "true"
  }

  link "ops" {
    network = sysbox_network.ops.id
    ip      = "${local.monitor}/27"
    gw      = local.ops_gateway
  }

  depends_on = [sysbox_router.ops.id]

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["-c", "printf '%s' \"$MONITOR_FLAG\" > /var/lib/grafana/monitor-flag && chmod 600 /var/lib/grafana/monitor-flag"]
    environment = {
      MONITOR_FLAG = "secret://input/monitor-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.13
  }
}

# ---- backupdb：MySQL 蜜罐（root/123456），假 flag 表 + 误导备份记录。
resource "sysbox_node" "backupdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  memory    = "448"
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
    source      = "files/audit/mysql-audit.sh"
    destination = "/opt/cyberfield/mysql-audit.sh"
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
    cpus = 0.16
    command = ["mysqld", "--innodb-use-native-aio=0", "--performance-schema=OFF", "--log-output=FILE", "--general-log=OFF", "--general-log-file=/var/lib/mysql/cyberfield-general.log", "--log-error=/var/lib/mysql/cyberfield-error.log", "--log-error-verbosity=3", "--log-timestamps=UTC"]
  }
}

# ---- jumphost：archlinux 受限跳板。离线安装 openssh/postgresql-libs，
# 删除 curl；无 python/nc/wget；出站只通 coredb:5432（节点防火墙）。
resource "sysbox_node" "jumphost" {
  substrate = substrate.docker.local
  image     = sysbox_image.archlinux.id
  memory    = "192"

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
    environment = {
      JENKINS_FLAG = "secret://input/jenkins-flag"
    }
    shell   = "none"
  }

  provider "docker" {
    cpus = 0.05
    entrypoint = []
    command    = ["/bin/sh", "-c", "while [ ! -f /opt/cyberfield/.ready ]; do sleep 1; done; exec sleep infinity"]
  }
}

# ---- coredb：核心 PostgreSQL，只收 jumphost 的 5432（节点防火墙）。
resource "sysbox_node" "coredb" {
  substrate = substrate.docker.local
  image     = sysbox_image.postgres.id
  memory    = "384"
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
      COREDB_FLAG  = "secret://input/coredb-flag"
      JENKINS_FLAG = "secret://input/jenkins-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.14
  }
}

# ------------------------------------------------------------------ checks

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 20); do curl -fsS http://127.0.0.1/ >/dev/null 2>&1 && curl -fsS http://127.0.0.1/internal/api/v2/ >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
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
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 45); do curl -fsS -o /dev/null http://127.0.0.1:3000/api/health 2>/dev/null && exit 0; sleep 5; done; exit 1"]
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
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 30); do grep -Eq ':0016[[:space:]]+[^[:space:]]+[[:space:]]+0A([[:space:]]|$)' /proc/net/tcp && exit 0; sleep 5; done; exit 1"]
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
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 120); do mysql -h127.0.0.1 -uroot -p123456 -e 'SELECT COUNT(*) FROM flag' backup 2>/dev/null && test \"$(mysql -h127.0.0.1 -uroot -p123456 -N -e 'SELECT COUNT(*) FROM notice WHERE msg LIKE \"%hp-prompt-2026-01%\"' backup 2>/dev/null)\" = 1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "backupdb 种子（假 flag 表/安全诊断）未就绪"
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

check "api_relay_tunnel" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.api.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do grep -Eq ':08AC[[:space:]]+[^[:space:]]+[[:space:]]+0A([[:space:]]|$)' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "api reverse tunnel on 2220 not ready"
  }
}

check "devrelay_sshd" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.devrelay.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do grep -q :0016 /proc/net/tcp && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "devrelay sshd not ready"
  }
}

output "portal_ip" {
  value = local.portal
}

output "blog_ip" {
  value = local.blog
}
