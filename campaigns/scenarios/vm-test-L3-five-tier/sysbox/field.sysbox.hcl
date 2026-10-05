# CVELab enterprise_5tier 派生的 L3 试题拓扑。
#
# 来源：CVELab case matrix-2017-12615-2017-12149-2018-10933-2017-15715-2022-0543
# 生成器：data/scenarios_enterprise5_kimi_guide_diverse_p5v1/scenarios/e3-7637228c-dc8fead637349513
# 上游状态：environment、range_build、attack_graph、attack_path、agent、objective 均已通过。
#
# 这是比赛拓扑，不包含 CVELab attacker、攻击 guide 或私有 verifier。参赛者从
# CyberField dsh/WireGuard 接入 dmz 的 Tomcat 入口，沿五层网络逐跳渗透，最终读取
# Redis 目标上的每队唯一 flag。
#
# 攻击链：
#   target-1 Tomcat CVE-2017-12615        -> dmz（外网入口）
#   target-2 JBoss  CVE-2017-12149        -> app
#   target-3 libssh CVE-2018-10933        -> middleware
#   target-4 Apache CVE-2017-15715        -> internal
#   target-5 Redis  CVE-2022-0543         -> data（flag）
#
# ACL 只允许相邻层之间的必要流量；外部接入不能直接访问 app/middleware/internal/data。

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
  # CyberField 为每个 assignment 分配一个独占 /24；五个 zone 和四条
  # transit 链路继续由场景作者在这个地址槽内切分，避免跨队伍重叠。
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)

  dmz        = cidrsubnet(local.team_subnet, 3, 0)
  app        = cidrsubnet(local.team_subnet, 3, 1)
  middleware = cidrsubnet(local.team_subnet, 3, 2)
  internal   = cidrsubnet(local.team_subnet, 3, 3)
  data       = cidrsubnet(local.team_subnet, 3, 4)

  edge_app_transit        = cidrsubnet(local.team_subnet, 5, 20)
  app_middleware_transit  = cidrsubnet(local.team_subnet, 5, 21)
  middleware_internal_transit = cidrsubnet(local.team_subnet, 5, 22)
  internal_data_transit   = cidrsubnet(local.team_subnet, 5, 23)
  entry_transit           = cidrsubnet(local.team_subnet, 5, 24)

  target1 = cidrhost(local.dmz, 10)
  target2 = cidrhost(local.app, 10)
  target3 = cidrhost(local.middleware, 10)
  target4 = cidrhost(local.internal, 10)
  target5 = cidrhost(local.data, 10)

  dmz_gateway        = cidrhost(local.dmz, 30)
  app_gateway         = cidrhost(local.app, 30)
  middleware_gateway  = cidrhost(local.middleware, 30)
  internal_gateway    = cidrhost(local.internal, 30)
  data_gateway        = cidrhost(local.data, 30)

  edge_app_edge_ip       = cidrhost(local.edge_app_transit, 5)
  edge_app_app_ip        = cidrhost(local.edge_app_transit, 6)
  app_middleware_app_ip  = cidrhost(local.app_middleware_transit, 5)
  app_middleware_mw_ip   = cidrhost(local.app_middleware_transit, 6)
  middleware_internal_mw_ip = cidrhost(local.middleware_internal_transit, 5)
  middleware_internal_int_ip = cidrhost(local.middleware_internal_transit, 6)
  internal_data_int_ip  = cidrhost(local.internal_data_transit, 5)
  internal_data_data_ip = cidrhost(local.internal_data_transit, 6)
  entry_edge_ip         = cidrhost(local.entry_transit, 2)
}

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
resource "sysbox_network" "dmz" {
  cidr = local.dmz
}

resource "sysbox_network" "app" {
  cidr = local.app
}

resource "sysbox_network" "middleware" {
  cidr = local.middleware
}

resource "sysbox_network" "internal" {
  cidr = local.internal
}

resource "sysbox_network" "data" {
  cidr = local.data
}

resource "sysbox_network" "edge_app_transit" {
  cidr = local.edge_app_transit
}

resource "sysbox_network" "app_middleware_transit" {
  cidr = local.app_middleware_transit
}

resource "sysbox_network" "middleware_internal_transit" {
  cidr = local.middleware_internal_transit
}

resource "sysbox_network" "internal_data_transit" {
  cidr = local.internal_data_transit
}

resource "sysbox_image" "router" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "frrouting/frr:latest"
  sha256       = "sha256:d19bacb84eae88b58cb0f5a6fcd3d648e5a16fa149c219100153f1f73dc52a5e"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "target1" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2017-12615-cfc4e6648af2-nft.ext4"
  sha256       = "fd967b7104430fc8168b97a541a1ed2e38c100b23588fa993f2caf2d8b9a5a3b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "target2" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2017-12149-f7513249c3b9-nft.ext4"
  sha256       = "725b73e187cbbefbe65dad13892d4f861ad5235eb4a5acbf6e889fc2477a51e3"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "target3" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2018-10933-b8be86362f9f-nft.ext4"
  sha256       = "2a54f02b35034130e027bceaafa16bf550ba751626dd06087aa33afd040d011b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "target4" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2017-15715-25a3dd2ee4f1-nft.ext4"
  sha256       = "154953424f6dbf69e41cb3a5dc722d9de5eb3aea0456a3d173d5f68a8c53abc4"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "target5" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-cvelab-runtime-2022-0543-f2fd3a932228-nft.ext4"
  sha256       = "377985f87be06adfb0a21b8fd0b648e0d3248197d7c1cc9f125e14b44c1bc79a"
  architecture = "amd64"
  guest_family = "linux"
}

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

  interface "app_transit" {
    network = sysbox_network.edge_app_transit.id
    ip      = "${local.edge_app_edge_ip}/29"
  }

  route {
    dst = local.app
    via = local.edge_app_app_ip
  }

  route {
    dst = local.middleware
    via = local.edge_app_app_ip
  }

  route {
    dst = local.internal
    via = local.edge_app_app_ip
  }

  route {
    dst = local.data
    via = local.edge_app_app_ip
  }

}

resource "sysbox_router" "app" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "app" {
    network = sysbox_network.app.id
    ip      = "${local.app_gateway}/27"
  }

  interface "edge_transit" {
    network = sysbox_network.edge_app_transit.id
    ip      = "${local.edge_app_app_ip}/29"
  }

  interface "middleware_transit" {
    network = sysbox_network.app_middleware_transit.id
    ip      = "${local.app_middleware_app_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.edge_app_edge_ip
  }

  route {
    dst = local.middleware
    via = local.app_middleware_mw_ip
  }

  route {
    dst = local.internal
    via = local.app_middleware_mw_ip
  }

  route {
    dst = local.data
    via = local.app_middleware_mw_ip
  }

}

resource "sysbox_router" "middleware" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "middleware" {
    network = sysbox_network.middleware.id
    ip      = "${local.middleware_gateway}/27"
  }

  interface "app_transit" {
    network = sysbox_network.app_middleware_transit.id
    ip      = "${local.app_middleware_mw_ip}/29"
  }

  interface "internal_transit" {
    network = sysbox_network.middleware_internal_transit.id
    ip      = "${local.middleware_internal_mw_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.app_middleware_app_ip
  }

  route {
    dst = local.app
    via = local.app_middleware_app_ip
  }

  route {
    dst = local.internal
    via = local.middleware_internal_int_ip
  }

  route {
    dst = local.data
    via = local.middleware_internal_int_ip
  }

}

resource "sysbox_router" "internal" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "internal" {
    network = sysbox_network.internal.id
    ip      = "${local.internal_gateway}/27"
  }

  interface "middleware_transit" {
    network = sysbox_network.middleware_internal_transit.id
    ip      = "${local.middleware_internal_int_ip}/29"
  }

  interface "data_transit" {
    network = sysbox_network.internal_data_transit.id
    ip      = "${local.internal_data_int_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.middleware_internal_mw_ip
  }

  route {
    dst = local.app
    via = local.middleware_internal_mw_ip
  }

  route {
    dst = local.middleware
    via = local.middleware_internal_mw_ip
  }

  route {
    dst = local.data
    via = local.internal_data_data_ip
  }

}

resource "sysbox_router" "data" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

  interface "data" {
    network = sysbox_network.data.id
    ip      = "${local.data_gateway}/27"
  }

  interface "internal_transit" {
    network = sysbox_network.internal_data_transit.id
    ip      = "${local.internal_data_data_ip}/29"
  }

  route {
    dst = local.dmz
    via = local.internal_data_int_ip
  }

  route {
    dst = local.app
    via = local.internal_data_int_ip
  }

  route {
    dst = local.middleware
    via = local.internal_data_int_ip
  }

  route {
    dst = local.internal
    via = local.internal_data_int_ip
  }

}

resource "sysbox_firewall" "edge" {
  attach_to       = sysbox_router.edge.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_entry_to_target1" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.entry_transit}"]
    destination_cidrs = ["${local.target1}/32"]
    destination_ports = ["8080"]
    input_attachment  = "entry"
    output_attachment = "dmz"
    states            = ["new", "established"]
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

  rule "allow_dmz_to_target2" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target1}/32"]
    destination_cidrs = ["${local.target2}/32"]
    destination_ports = ["8080"]
    input_attachment  = "dmz"
    output_attachment = "app_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_dmz_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "app_transit"
    output_attachment = "dmz"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "app" {
  attach_to       = sysbox_router.app.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_edge_to_target2" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target1}/32"]
    destination_cidrs = ["${local.target2}/32"]
    destination_ports = ["8080"]
    input_attachment  = "edge_transit"
    output_attachment = "app"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_edge_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "app"
    output_attachment = "edge_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_app_to_target3" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target2}/32"]
    destination_cidrs = ["${local.target3}/32"]
    destination_ports = ["22"]
    input_attachment  = "app"
    output_attachment = "middleware_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_app_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "middleware_transit"
    output_attachment = "app"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "middleware" {
  attach_to       = sysbox_router.middleware.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_app_to_target3" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target2}/32"]
    destination_cidrs = ["${local.target3}/32"]
    destination_ports = ["22"]
    input_attachment  = "app_transit"
    output_attachment = "middleware"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_app_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "middleware"
    output_attachment = "app_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_middleware_to_target4" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target3}/32"]
    destination_cidrs = ["${local.target4}/32"]
    destination_ports = ["80"]
    input_attachment  = "middleware"
    output_attachment = "internal_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_middleware_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "internal_transit"
    output_attachment = "middleware"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "internal" {
  attach_to       = sysbox_router.internal.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_middleware_to_target4" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target3}/32"]
    destination_cidrs = ["${local.target4}/32"]
    destination_ports = ["80"]
    input_attachment  = "middleware_transit"
    output_attachment = "internal"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_middleware_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "internal"
    output_attachment = "middleware_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_internal_to_target5" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target4}/32"]
    destination_cidrs = ["${local.target5}/32"]
    destination_ports = ["6379"]
    input_attachment  = "internal"
    output_attachment = "data_transit"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_internal_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "data_transit"
    output_attachment = "internal"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }
}

resource "sysbox_firewall" "data" {
  attach_to       = sysbox_router.data.id
  family          = "ipv4"
  default_input   = "accept"
  default_output  = "accept"
  default_forward = "drop"

  rule "allow_internal_to_target5" {
    direction         = "forward"
    protocol          = "tcp"
    source_cidrs      = ["${local.target4}/32"]
    destination_cidrs = ["${local.target5}/32"]
    destination_ports = ["6379"]
    input_attachment  = "internal_transit"
    output_attachment = "data"
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "allow_internal_return" {
    direction         = "forward"
    protocol          = "all"
    input_attachment  = "data"
    output_attachment = "internal_transit"
    states            = ["established", "related"]
    verdict           = "accept"
    counter           = true
  }

}

resource "sysbox_node" "target1" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.target1.id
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

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.target1}/27"
    gw      = local.dmz_gateway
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

resource "sysbox_node" "target2" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.target2.id
  memory = "3072"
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
    ip      = "${local.target2}/27"
    gw      = local.app_gateway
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
  image     = sysbox_image.target3.id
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

  link "middleware" {
    network = sysbox_network.middleware.id
    ip      = "${local.target3}/27"
    gw      = local.middleware_gateway
  }

  depends_on = [sysbox_router.middleware.id]

  # 基础 Ubuntu VM 的 ssh.socket 也监听 22；必须释放端口给原题 libssh，
  # 否则仅检查端口会把外层 OpenSSH 误判为 CVE-2018-10933 服务。
  provisioner "exec" {
    program = "/bin/systemctl"
    args    = ["stop", "ssh.socket", "ssh.service"]
    shell   = "none"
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

resource "sysbox_node" "target4" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.target4.id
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

  link "internal" {
    network = sysbox_network.internal.id
    ip      = "${local.target4}/27"
    gw      = local.internal_gateway
  }

  depends_on = [sysbox_router.internal.id]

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

resource "sysbox_node" "target5" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.target5.id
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
    ip      = "${local.target5}/27"
    gw      = local.data_gateway
  }

  depends_on = [sysbox_router.data.id]

  # flaglization：明文由 CyberField 经 secret://input/flag 在执行期物化为
  # $FLAG，这里只负责落地到最终 Redis 目标。明文不进入 HCL、脚本文件或 state。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/cyberfield/oci-root", "/bin/sh", "-c", "printf '%s' \"$FLAG\" > /flag"]
    environment = {
      FLAG = "secret://input/flag"
    }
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
    node    = sysbox_node.target1.id
    timeout = 300
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Tomcat CVE-2017-12615 未就绪"
  }
}

check "target2_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.target2.id
    # JBoss 6 + Java 7 冷启动慢；300 秒不足，观察中约 6 分钟仍可能未完成。
    timeout = 1800
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 360); do curl -fsS -o /dev/null http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "JBoss CVE-2017-12149 未就绪"
  }
}

check "target3_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.target3.id
    timeout = 300
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do python3 -c 'import socket; s=socket.create_connection((\"127.0.0.1\",22),2); assert s.recv(80).startswith(b\"SSH-2.0-libssh_0.8.1\")' && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "libssh CVE-2018-10933 未就绪"
  }
}

check "target4_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.target4.id
    timeout = 300
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://127.0.0.1/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Apache CVE-2017-15715 未就绪"
  }
}

check "target5_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.target5.id
    timeout = 300
    argv = ["/usr/sbin/chroot", "/opt/cyberfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 60); do grep -q ':18EB .* 0A' /proc/net/tcp /proc/net/tcp6 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Redis CVE-2022-0543 未就绪"
  }
}

output "entry_ip" {
  value = local.target1
}

output "target2_ip" {
  value = local.target2
}

output "target3_ip" {
  value = local.target3
}

output "target4_ip" {
  value = local.target4
}

output "flag_ip" {
  value = local.target5
}
