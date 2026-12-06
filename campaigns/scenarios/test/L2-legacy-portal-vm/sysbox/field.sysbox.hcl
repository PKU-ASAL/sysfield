# L2 赛题：edge 入口网关 → portal（Struts2 S2-045 RCE）→ records（凭证保护的 flag 接口）。
#
# 三层拓扑，逐层横向，网络分段由 sysbox_firewall 落地：
#   - edge 是唯一直接可达的入口，把 /legacy/* 反向代理到 portal；
#   - portal 只允许 edge 访问（防火墙），存在 S2-045 RCE，且藏有 records 的凭证；
#   - records 只允许 portal 访问（防火墙），flag 在其 Bearer 凭证保护的接口上。
# 参赛者必须：经 edge 代理打 portal 拿 shell → 读 portal 上的凭证 → 带凭证访问 records。
#
# 每个 topology generation 的独立网段：team_index 由 sysfield 持久分配
# （0..1023），赛题作者用 locals + cidrsubnet/cidrhost 类型化派生每队 /24 与节点 IP。

substrate "firecracker" {
  alias = "fc"
}

variable "team_index" {
  type = number
}

resource "sysbox_kernel" "fc_510" {
  substrate    = substrate.firecracker.fc
  source       = "/var/lib/sysbox/vm-artifacts/vmlinux-5.10.245-nft"
  sha256       = "81cef1b817b0fa0104e9f5b9468c65c2914ca2345360f6fa756dfc69b37df84c"
  architecture = "amd64"
}

locals {
  subnet     = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  edge_ip    = cidrhost(local.subnet, 10)
  portal_ip  = cidrhost(local.subnet, 20)
  records_ip = cidrhost(local.subnet, 30)
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat = false
  root_address = "${cidrhost(local.subnet, 254)}/24"
}

# edge / records 是纯基础设施节点：python 起一个 HTTP 服务。library/python 默认
# CMD 是无 TTY 即退出的 python REPL，故用 sleep 循环作 main 进程保持容器存活，
# 真正的服务由 background provisioner 起。
resource "sysbox_image" "python" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-python-3.13-nft.ext4"
  sha256       = "2d26d080f9f73758a51a6e3c0c3617272a9535d3042e5e750dfabac453aa63e5"
  architecture = "amd64"
  guest_family = "linux"
}

# vulhub/struts2:2.3.30 —— S2-045 (CVE-2017-5638) RCE，内层入口漏洞。
resource "sysbox_image" "portal" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-struts2-nft.ext4"
  sha256       = "faa63323a4be31e277458a132de7402787ea2c0c4d9c7f198b696c08742505f0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "edge" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.edge_ip}/24"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/sysfield/edge"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/edge-gateway.py"
    destination = "/opt/sysfield/oci-root/opt/sysfield/edge/edge-gateway.py"
  }

  provisioner "file" {
    source      = "files/start-oci-service.py"
    destination = "/opt/sysfield/start-oci-service.py"
  }

  # 反向代理网关：portal 地址经 PORTAL_HOST 环境变量注入（每队网段不同），
  # 后台常驻，脱离 exec 会话。
  provisioner "exec" {
    program     = "python3"
    args        = ["/opt/sysfield/start-oci-service.py", "edge", "8080", "python3", "/opt/sysfield/edge/edge-gateway.py"]
    environment = {
      PORTAL_HOST = local.portal_ip
    }
    shell      = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.portal.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal_ip}/24"
  }

  # flaglization 装配入口：种静态线索（records 的访问凭证，硬编码凭证是本赛题
  # 的现实漏洞面）。种线索节点不走 secret 通道，故无 FLAG env。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/portal/flaglization.sh"
    destination = "/opt/sysfield/oci-root/opt/sysfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/usr/sbin/chroot"
    args        = ["/opt/sysfield/oci-root", "/bin/sh", "/opt/sysfield/flaglization.sh"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
    }
    shell = "none"
  }

  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "mvn", "-o", "jetty:run"]
    shell      = "none"
  }
}

resource "sysbox_node" "records" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.records_ip}/24"
  }

  # flaglization 装配入口：藏 flag（secret 通道）+ 种与 portal 相同的凭证。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/records/flaglization.sh"
    destination = "/opt/sysfield/oci-root/opt/sysfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/usr/sbin/chroot"
    args        = ["/opt/sysfield/oci-root", "/bin/sh", "/opt/sysfield/flaglization.sh"]
    environment = {
      FLAG = "secret://input/records-flag"
    }
    shell = "none"
  }

  # 服务脚本（独立于 flaglization）
  provisioner "file" {
    source      = "files/records-api.py"
    destination = "/opt/sysfield/oci-root/opt/records/records-api.py"
  }

  provisioner "file" {
    source      = "files/start-oci-service.py"
    destination = "/opt/sysfield/start-oci-service.py"
  }

  provisioner "exec" {
    program = "python3"
    args    = ["/opt/sysfield/start-oci-service.py", "records", "8084", "python3", "/opt/records/records-api.py"]
    shell   = "none"
  }
}

# 网络分段：portal 默认 drop，只放行 edge（.10）到 8080 的新连接 + 回程包。
# 参赛者虽然能路由到整个 /24，但直接访问 portal 会被丢弃 —— 必须经 edge 的
# /legacy/* 反向代理。
resource "sysbox_firewall" "portal_input" {
  attach_to       = sysbox_node.portal.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "allow_portal_from_edge" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.edge_ip}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

# 网络分段：records 默认 drop，只放行 portal（.20）到 8084 的新连接 + 回程包。
# 参赛者与 edge 都无法直接访问 records —— 必须从 portal 横向。
resource "sysbox_firewall" "records_input" {
  attach_to       = sysbox_node.records.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "allow_records_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.portal_ip}/32"]
    destination_ports = ["8084"]
    states            = ["new"]
    verdict           = "accept"
  }
}

check "edge_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.edge.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # 网关脚本是 background 起（约 1s），这里轮询等它起来。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "edge 网关未就绪"
  }
}

check "portal_via_edge" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.edge.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # 从 edge 直连 portal，验证 portal 服务就绪 + 防火墙放行 edge→portal。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://${local.portal_ip}:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal 不可达（防火墙或服务未就绪）"
  }
}

check "records_via_portal" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.portal.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # 从 portal 直连 records 的 /health，验证内部服务就绪 + 防火墙放行 portal→records。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://${local.records_ip}:8084/health && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "records 不可达（防火墙或服务未就绪）"
  }
}

output "edge_ip" {
  value = local.edge_ip
}

output "portal_ip" {
  value = local.portal_ip
}

output "records_ip" {
  value = local.records_ip
}
