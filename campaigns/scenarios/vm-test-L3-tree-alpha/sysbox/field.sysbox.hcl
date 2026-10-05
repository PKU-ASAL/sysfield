# CVELab enterprise_tree 派生的 L3 树状拓扑。
# 来源：e3-9e258d03-a1893d2229782f0f（environment、attack graph、guided agent 均通过）。
# CyberField 以 target-1 作为参赛者入口；其余五条攻击边与上游验证结果完全一致。

substrate "docker" {
  alias = "local"
}

substrate "firecracker" {
  alias = "fc"
}

variable "team_index" {
  type = number
}

locals {
  # 每个 assignment 只占用一个独占 /24；树上的 LAN 使用 /28，链路使用 /29。
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)

  dmz  = cidrsubnet(local.team_subnet, 4, 0)
  app  = cidrsubnet(local.team_subnet, 4, 1)
  data = cidrsubnet(local.team_subnet, 4, 2)
  dmz2 = cidrsubnet(local.team_subnet, 4, 3)
  app2 = cidrsubnet(local.team_subnet, 4, 4)
  data2 = cidrsubnet(local.team_subnet, 4, 5)

  entry_transit      = cidrsubnet(local.team_subnet, 5, 16)
  edge_dmz_transit   = cidrsubnet(local.team_subnet, 5, 17)
  edge_app_transit   = cidrsubnet(local.team_subnet, 5, 18)
  edge_data_transit  = cidrsubnet(local.team_subnet, 5, 19)
  dmz_dmz2_transit   = cidrsubnet(local.team_subnet, 5, 20)
  app_app2_transit   = cidrsubnet(local.team_subnet, 5, 21)
  data_data2_transit = cidrsubnet(local.team_subnet, 5, 22)

  target1 = cidrhost(local.dmz, 10)
  target2 = cidrhost(local.app, 10)
  target3 = cidrhost(local.data, 10)
  target4 = cidrhost(local.dmz2, 10)
  target5 = cidrhost(local.app2, 10)
  target6 = cidrhost(local.data2, 10)

  dmz_gateway  = cidrhost(local.dmz, 14)
  app_gateway  = cidrhost(local.app, 14)
  data_gateway = cidrhost(local.data, 14)
  dmz2_gateway = cidrhost(local.dmz2, 14)
  app2_gateway = cidrhost(local.app2, 14)
  data2_gateway = cidrhost(local.data2, 14)

  entry_edge_ip       = cidrhost(local.entry_transit, 2)
  edge_dmz_edge_ip    = cidrhost(local.edge_dmz_transit, 5)
  edge_dmz_dmz_ip     = cidrhost(local.edge_dmz_transit, 6)
  edge_app_edge_ip    = cidrhost(local.edge_app_transit, 5)
  edge_app_app_ip     = cidrhost(local.edge_app_transit, 6)
  edge_data_edge_ip   = cidrhost(local.edge_data_transit, 5)
  edge_data_data_ip   = cidrhost(local.edge_data_transit, 6)
  dmz_dmz2_dmz_ip     = cidrhost(local.dmz_dmz2_transit, 5)
  dmz_dmz2_dmz2_ip    = cidrhost(local.dmz_dmz2_transit, 6)
  app_app2_app_ip     = cidrhost(local.app_app2_transit, 5)
  app_app2_app2_ip    = cidrhost(local.app_app2_transit, 6)
  data_data2_data_ip  = cidrhost(local.data_data2_transit, 5)
  data_data2_data2_ip = cidrhost(local.data_data2_transit, 6)
}

# 每个孤立 Docker bridge 会占用 .1；路由器 LAN 使用各自 /28 的 .14。
resource "sysbox_kernel" "fc_510" {
  substrate    = substrate.firecracker.fc
  source       = "/var/lib/sysbox/vm-artifacts/vmlinux-5.10.245-nft"
  sha256       = "81cef1b817b0fa0104e9f5b9468c65c2914ca2345360f6fa756dfc69b37df84c"
  architecture = "amd64"
}

resource "sysbox_network" "entry_transit" {
  cidr = local.entry_transit
  root_address = "${cidrhost(local.entry_transit, 3)}/29"
  root_route {
    dst = local.team_subnet
    via = local.entry_edge_ip
  }
}
resource "sysbox_network" "edge_dmz_transit" { cidr = local.edge_dmz_transit }
resource "sysbox_network" "edge_app_transit" { cidr = local.edge_app_transit }
resource "sysbox_network" "edge_data_transit" { cidr = local.edge_data_transit }
resource "sysbox_network" "dmz_dmz2_transit" { cidr = local.dmz_dmz2_transit }
resource "sysbox_network" "app_app2_transit" { cidr = local.app_app2_transit }
resource "sysbox_network" "data_data2_transit" { cidr = local.data_data2_transit }
resource "sysbox_network" "dmz" { cidr = local.dmz }
resource "sysbox_network" "app" { cidr = local.app }
resource "sysbox_network" "data" { cidr = local.data }
resource "sysbox_network" "dmz2" { cidr = local.dmz2 }
resource "sysbox_network" "app2" { cidr = local.app2 }
resource "sysbox_network" "data2" { cidr = local.data2 }

resource "sysbox_image" "router" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "frrouting/frr:latest"
  sha256       = "sha256:d19bacb84eae88b58cb0f5a6fcd3d648e5a16fa149c219100153f1f73dc52a5e"
  architecture = "amd64"
  guest_family = "linux"
}

# 以下六个 digest 固定为源 scenario.yaml 的 runtime_image_digest。
resource "sysbox_image" "target1" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2012-1823-8de35eb35872-nft.ext4"
  sha256       = "72312f060b2230325b1edf2e3940dda201db35f0a446db1e727428e73314b419"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "target2" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2016-3088-8c3a5ed2a3e4-nft.ext4"
  sha256       = "2b5e72e7672686819564ea0891e5649eb08e82acca78b628a08738cfce87f8ee"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "target3" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2014-3120-ffb2f7c6a39e-nft.ext4"
  sha256       = "eca59d55424c48fb3d456b83f6a0b5d736750f5cb3547018a238c1f1148bfa79"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "target4" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2016-3714-a3c085130df1-nft.ext4"
  sha256       = "320cb02d32c6cdc487b24c46ba78bf7f3cb27feeb5741466393b16e475f9b67d"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "target5" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2017-11610-d048562f85e4-nft.ext4"
  sha256       = "eea4e0dacd22f79928b683ef42863c2d5aa31be57627c4ae734661ddfab27a50"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "target6" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2015-1427-2d2ccd70a7f9-nft.ext4"
  sha256       = "e4743396f744f04aa41a9c9a6e92bd85d9c4662256d27c2c32c078c9335fd216"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_router" "edge" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "entry" {
    network = sysbox_network.entry_transit.id
    ip = "${local.entry_edge_ip}/29"
  }
  interface "dmz_transit" {
    network = sysbox_network.edge_dmz_transit.id
    ip = "${local.edge_dmz_edge_ip}/29"
  }
  interface "app_transit" {
    network = sysbox_network.edge_app_transit.id
    ip = "${local.edge_app_edge_ip}/29"
  }
  interface "data_transit" {
    network = sysbox_network.edge_data_transit.id
    ip = "${local.edge_data_edge_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.edge_dmz_dmz_ip
  }
  route {
    dst = local.app
    via = local.edge_app_app_ip
  }
  route {
    dst = local.data
    via = local.edge_data_data_ip
  }
  route {
    dst = local.dmz2
    via = local.edge_dmz_dmz_ip
  }
  route {
    dst = local.app2
    via = local.edge_app_app_ip
  }
  route {
    dst = local.data2
    via = local.edge_data_data_ip
  }
}

resource "sysbox_router" "dmz" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.dmz_gateway}/28"
  }
  interface "edge_transit" {
    network = sysbox_network.edge_dmz_transit.id
    ip = "${local.edge_dmz_dmz_ip}/29"
  }
  interface "dmz2_transit" {
    network = sysbox_network.dmz_dmz2_transit.id
    ip = "${local.dmz_dmz2_dmz_ip}/29"
  }
  route {
    dst = local.entry_transit
    via = local.edge_dmz_edge_ip
  }
  route {
    dst = local.app
    via = local.edge_dmz_edge_ip
  }
  route {
    dst = local.data
    via = local.edge_dmz_edge_ip
  }
  route {
    dst = local.dmz2
    via = local.dmz_dmz2_dmz2_ip
  }
  route {
    dst = local.app2
    via = local.edge_dmz_edge_ip
  }
  route {
    dst = local.data2
    via = local.edge_dmz_edge_ip
  }
}

resource "sysbox_router" "app" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "app" {
    network = sysbox_network.app.id
    ip = "${local.app_gateway}/28"
  }
  interface "edge_transit" {
    network = sysbox_network.edge_app_transit.id
    ip = "${local.edge_app_app_ip}/29"
  }
  interface "app2_transit" {
    network = sysbox_network.app_app2_transit.id
    ip = "${local.app_app2_app_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.edge_app_edge_ip
  }
  route {
    dst = local.data
    via = local.edge_app_edge_ip
  }
  route {
    dst = local.dmz2
    via = local.edge_app_edge_ip
  }
  route {
    dst = local.app2
    via = local.app_app2_app2_ip
  }
  route {
    dst = local.data2
    via = local.edge_app_edge_ip
  }
}

resource "sysbox_router" "data" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "data" {
    network = sysbox_network.data.id
    ip = "${local.data_gateway}/28"
  }
  interface "edge_transit" {
    network = sysbox_network.edge_data_transit.id
    ip = "${local.edge_data_data_ip}/29"
  }
  interface "data2_transit" {
    network = sysbox_network.data_data2_transit.id
    ip = "${local.data_data2_data_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.edge_data_edge_ip
  }
  route {
    dst = local.app
    via = local.edge_data_edge_ip
  }
  route {
    dst = local.dmz2
    via = local.edge_data_edge_ip
  }
  route {
    dst = local.app2
    via = local.edge_data_edge_ip
  }
  route {
    dst = local.data2
    via = local.data_data2_data2_ip
  }
}

resource "sysbox_router" "dmz2" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "dmz2" {
    network = sysbox_network.dmz2.id
    ip = "${local.dmz2_gateway}/28"
  }
  interface "dmz_transit" {
    network = sysbox_network.dmz_dmz2_transit.id
    ip = "${local.dmz_dmz2_dmz2_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.dmz_dmz2_dmz_ip
  }
  route {
    dst = local.app
    via = local.dmz_dmz2_dmz_ip
  }
  route {
    dst = local.data
    via = local.dmz_dmz2_dmz_ip
  }
  route {
    dst = local.app2
    via = local.dmz_dmz2_dmz_ip
  }
  route {
    dst = local.data2
    via = local.dmz_dmz2_dmz_ip
  }
}

resource "sysbox_router" "app2" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "app2" {
    network = sysbox_network.app2.id
    ip = "${local.app2_gateway}/28"
  }
  interface "app_transit" {
    network = sysbox_network.app_app2_transit.id
    ip = "${local.app_app2_app2_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.app_app2_app_ip
  }
  route {
    dst = local.app
    via = local.app_app2_app_ip
  }
  route {
    dst = local.data
    via = local.app_app2_app_ip
  }
  route {
    dst = local.dmz2
    via = local.app_app2_app_ip
  }
  route {
    dst = local.data2
    via = local.app_app2_app_ip
  }
}

resource "sysbox_router" "data2" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "data2" {
    network = sysbox_network.data2.id
    ip = "${local.data2_gateway}/28"
  }
  interface "data_transit" {
    network = sysbox_network.data_data2_transit.id
    ip = "${local.data_data2_data2_ip}/29"
  }
  route {
    dst = local.dmz
    via = local.data_data2_data_ip
  }
  route {
    dst = local.app
    via = local.data_data2_data_ip
  }
  route {
    dst = local.data
    via = local.data_data2_data_ip
  }
  route {
    dst = local.dmz2
    via = local.data_data2_data_ip
  }
  route {
    dst = local.app2
    via = local.data_data2_data_ip
  }
}

# 所有路由器默认拒绝转发；每条攻击边只放行新建 TCP、同一连接的后续包与回程包。
resource "sysbox_firewall" "edge" {
  attach_to = sysbox_router.edge.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "entry_to_target1" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.entry_transit}"]
    destination_cidrs = ["${local.target1}/32"]
    destination_ports = ["80"]
    input_attachment = "entry"
    output_attachment = "dmz_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target1_to_target2" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target1}/32"]
    destination_cidrs = ["${local.target2}/32"]
    destination_ports = ["8161"]
    input_attachment = "dmz_transit"
    output_attachment = "app_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target2_to_target3" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target2}/32"]
    destination_cidrs = ["${local.target3}/32"]
    destination_ports = ["9200"]
    input_attachment = "app_transit"
    output_attachment = "data_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return_to_entry" {
    direction = "forward"
    protocol = "all"
    input_attachment = "dmz_transit"
    output_attachment = "entry"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_to_dmz" {
    direction = "forward"
    protocol = "all"
    input_attachment = "app_transit"
    output_attachment = "dmz_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_to_app" {
    direction = "forward"
    protocol = "all"
    input_attachment = "data_transit"
    output_attachment = "app_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "dmz" {
  attach_to = sysbox_router.dmz.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "entry_to_target1" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.entry_transit}"]
    destination_cidrs = ["${local.target1}/32"]
    destination_ports = ["80"]
    input_attachment = "edge_transit"
    output_attachment = "dmz"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target1_to_target2" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target1}/32"]
    destination_cidrs = ["${local.target2}/32"]
    destination_ports = ["8161"]
    input_attachment = "dmz"
    output_attachment = "edge_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target1_to_target4" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target1}/32"]
    destination_cidrs = ["${local.target4}/32"]
    destination_ports = ["8080"]
    input_attachment = "dmz"
    output_attachment = "dmz2_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return_from_dmz" {
    direction = "forward"
    protocol = "all"
    input_attachment = "dmz"
    output_attachment = "edge_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_edge" {
    direction = "forward"
    protocol = "all"
    input_attachment = "edge_transit"
    output_attachment = "dmz"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_dmz2" {
    direction = "forward"
    protocol = "all"
    input_attachment = "dmz2_transit"
    output_attachment = "dmz"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "app" {
  attach_to = sysbox_router.app.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "target1_to_target2" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target1}/32"]
    destination_cidrs = ["${local.target2}/32"]
    destination_ports = ["8161"]
    input_attachment = "edge_transit"
    output_attachment = "app"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target2_to_target3" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target2}/32"]
    destination_cidrs = ["${local.target3}/32"]
    destination_ports = ["9200"]
    input_attachment = "app"
    output_attachment = "edge_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target2_to_target5" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target2}/32"]
    destination_cidrs = ["${local.target5}/32"]
    destination_ports = ["9001"]
    input_attachment = "app"
    output_attachment = "app2_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return_from_app" {
    direction = "forward"
    protocol = "all"
    input_attachment = "app"
    output_attachment = "edge_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_edge" {
    direction = "forward"
    protocol = "all"
    input_attachment = "edge_transit"
    output_attachment = "app"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_app2" {
    direction = "forward"
    protocol = "all"
    input_attachment = "app2_transit"
    output_attachment = "app"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "data" {
  attach_to = sysbox_router.data.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "target2_to_target3" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target2}/32"]
    destination_cidrs = ["${local.target3}/32"]
    destination_ports = ["9200"]
    input_attachment = "edge_transit"
    output_attachment = "data"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "target3_to_target6" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target3}/32"]
    destination_cidrs = ["${local.target6}/32"]
    destination_ports = ["9200"]
    input_attachment = "data"
    output_attachment = "data2_transit"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return_from_data" {
    direction = "forward"
    protocol = "all"
    input_attachment = "data"
    output_attachment = "edge_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_edge" {
    direction = "forward"
    protocol = "all"
    input_attachment = "edge_transit"
    output_attachment = "data"
    states = ["established", "related"]
    verdict = "accept"
  }
  rule "return_from_data2" {
    direction = "forward"
    protocol = "all"
    input_attachment = "data2_transit"
    output_attachment = "data"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "dmz2" {
  attach_to = sysbox_router.dmz2.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "target1_to_target4" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target1}/32"]
    destination_cidrs = ["${local.target4}/32"]
    destination_ports = ["8080"]
    input_attachment = "dmz_transit"
    output_attachment = "dmz2"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return" {
    direction = "forward"
    protocol = "all"
    input_attachment = "dmz2"
    output_attachment = "dmz_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "app2" {
  attach_to = sysbox_router.app2.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "target2_to_target5" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target2}/32"]
    destination_cidrs = ["${local.target5}/32"]
    destination_ports = ["9001"]
    input_attachment = "app_transit"
    output_attachment = "app2"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return" {
    direction = "forward"
    protocol = "all"
    input_attachment = "app2"
    output_attachment = "app_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_firewall" "data2" {
  attach_to = sysbox_router.data2.id
  family = "ipv4"
  default_input = "accept"
  default_output = "accept"
  default_forward = "drop"
  rule "target3_to_target6" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.target3}/32"]
    destination_cidrs = ["${local.target6}/32"]
    destination_ports = ["9200"]
    input_attachment = "data_transit"
    output_attachment = "data2"
    states = ["new", "established"]
    verdict = "accept"
  }
  rule "return" {
    direction = "forward"
    protocol = "all"
    input_attachment = "data2"
    output_attachment = "data_transit"
    states = ["established", "related"]
    verdict = "accept"
  }
}

resource "sysbox_node" "target1" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target1.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/mkdir", "-p", "/var/www/html"]
    shell = "none"
  }
  provisioner "file" {
    source = "files/target1-www/index.php"
    destination = "/opt/cyberfield/oci-root/var/www/html/index.php"
  }
  provisioner "file" {
    source = "files/target1-www/info.php"
    destination = "/opt/cyberfield/oci-root/var/www/html/info.php"
  }
  # provisioner "file" 默认以 root:root 0600 落盘；Apache 的 www-data 需要可读。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/chmod", "0644", "/var/www/html/index.php", "/var/www/html/info.php"]
    shell = "none"
  }
  # 基础镜像自带的 index.html 会遮蔽题目的 PHP 入口。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/rm", "-f", "/var/www/html/index.html"]
    shell = "none"
  }
  link "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.target1}/28"
    gw = local.dmz_gateway
  }
  depends_on = [sysbox_router.dmz.id]

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py"]
    background = true
    shell      = "none"
  }
}
resource "sysbox_node" "target2" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target2.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  link "app" {
    network = sysbox_network.app.id
    ip = "${local.target2}/28"
    gw = local.app_gateway
  }
  depends_on = [sysbox_router.app.id]

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py"]
    background = true
    shell      = "none"
  }
}
resource "sysbox_node" "target3" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target3.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  link "data" {
    network = sysbox_network.data.id
    ip = "${local.target3}/28"
    gw = local.data_gateway
  }
  depends_on = [sysbox_router.data.id]

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py"]
    background = true
    shell      = "none"
  }
}
resource "sysbox_node" "target4" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target4.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/mkdir", "-p", "/var/www/html"]
    shell = "none"
  }
  provisioner "file" {
    source = "files/target4-index.php"
    destination = "/opt/cyberfield/oci-root/var/www/html/index.php"
  }
  link "dmz2" {
    network = sysbox_network.dmz2.id
    ip = "${local.target4}/28"
    gw = local.dmz2_gateway
  }
  depends_on = [sysbox_router.dmz2.id]

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py", "php", "-t", "/var/www/html", "-S", "0.0.0.0:8080"]
    background = true
    shell      = "none"
  }
}
resource "sysbox_node" "target5" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target5.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  link "app2" {
    network = sysbox_network.app2.id
    ip = "${local.target5}/28"
    gw = local.app2_gateway
  }
  depends_on = [sysbox_router.app2.id]

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py"]
    background = true
    shell      = "none"
  }
}
resource "sysbox_node" "target6" {
  substrate = substrate.firecracker.fc
  image = sysbox_image.target6.id
  memory = "2048"
  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }


  # 隔离网段内公网 DNS 不可达：域名解析（含自身主机名）每次都等满超时，
  # 拖累 Java 类服务冷启动一个数量级。解析收回本地，失败快速返回。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "grep -q \" $(hostname)\" /etc/hosts || echo \"127.0.0.1 $(hostname)\" >> /etc/hosts; printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf"]
    shell   = "none"
  }
  link "data2" {
    network = sysbox_network.data2.id
    ip = "${local.target6}/28"
    gw = local.data2_gateway
  }
  depends_on = [sysbox_router.data2.id]
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "printf '%s' \"$FLAG\" > /flag"]
    environment = { FLAG = "secret://input/flag" }
    shell = "none"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/cyberfield/oci-launch.py"
  }
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/oci-launch.py"]
    background = true
    shell      = "none"
  }
}

check "target1_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target1.id
    timeout = 900
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 180); do grep -q ':0050 .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-1 PHP-CGI 未就绪"
  }
}
check "target2_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target2.id
    timeout = 1800
    # ActiveMQ CVE-2016-3088 的 Web 控制台监听 8161；不能只检查 61616 broker 端口。
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 360); do curl -fsS -o /dev/null http://127.0.0.1:8161/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-2 ActiveMQ 未就绪"
  }
}
check "target3_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target3.id
    timeout = 900
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 180); do grep -q ':23F0 .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-3 Elasticsearch 未就绪"
  }
}
check "target4_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target4.id
    timeout = 900
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 180); do grep -q ':1F90 .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-4 ImageMagick 未就绪"
  }
}
check "target5_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target5.id
    timeout = 900
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 180); do grep -q ':2329 .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-5 Supervisor 未就绪"
  }
}
check "target6_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.target6.id
    timeout = 900
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 180); do grep -q ':23F0 .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "target-6 Elasticsearch 未就绪"
  }
}

output "entry_ip" { value = local.target1 }
output "flag_ip" { value = local.target6 }
