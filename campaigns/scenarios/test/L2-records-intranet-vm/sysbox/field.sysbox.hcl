# L2 赛题：web（Struts2 S2-045 RCE）→ 内部 records（flag 服务）。
#
# 两层拓扑：web 是直连入口，records 是「只允许 web 访问」的内部节点，flag 藏在
# records 上。参赛者必须先在 web 上拿 shell，再横向访问 records —— 这是 L1 单节点
# 「读 /flag」之外新引入的一层：flag 不在被攻破的节点上。
#
# 每个 topology generation 的独立网段：team_index 由 sysfield 持久分配
# （0..1023），赛题作者用 cidrsubnet/cidrhost 把它放进 base CIDR，类型化派生每队
# 的 /24 与节点 IP，避免字符串拼接。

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

resource "sysbox_network" "lab" {
  cidr = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  nat = false
  root_address = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 254)}/24"
}

# vulhub/struts2:2.3.30 —— S2-045 (CVE-2017-5638) RCE，入口漏洞。
resource "sysbox_image" "web" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-struts2-nft.ext4"
  sha256       = "faa63323a4be31e277458a132de7402787ea2c0c4d9c7f198b696c08742505f0"
  architecture = "amd64"
  guest_family = "linux"
}

# records 是纯基础设施节点：python 起一个静态文件 HTTP 服务，flag 就是其中
# 一个文件。library/python 默认 CMD 是无 TTY 即退出的 python REPL，故用
# sleep 循环作 main 进程保持容器存活，真正的服务由 background provisioner 起。
resource "sysbox_image" "records" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-python-3.13-nft.ext4"
  sha256       = "2d26d080f9f73758a51a6e3c0c3617272a9535d3042e5e750dfabac453aa63e5"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "web" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.web.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)}/24"
  }

  # flaglization：藏 web-flag（攻击链第 1 跳，struts2 RCE 后读文件）。
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/web/flaglization.sh"
    destination = "/opt/sysfield/oci-root/opt/sysfield/flaglization.sh"
  }
  provisioner "exec" {
    program     = "/usr/sbin/chroot"
    args        = ["/opt/sysfield/oci-root", "/bin/sh", "/opt/sysfield/flaglization.sh"]
    environment = {
      WEB_FLAG = "secret://input/web-flag"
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
  image     = sysbox_image.records.id
  vcpus     = 1
  memory    = "256"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 20)}/24"
  }

  # flaglization 装配入口：藏 flag 的「落地逻辑」在 files/records/flaglization.sh，
  # HCL 只保留「物化 secret → 调脚本」的注入通道。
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

  # 内部 flag 服务必须脱离 vsock provisioner 会话，否则 exec 返回后会立即退出。
  provisioner "file" {
    source      = "files/records/start-records.py"
    destination = "/opt/sysfield/start-records.py"
  }
  provisioner "exec" {
    program = "python3"
    args    = ["/opt/sysfield/start-records.py"]
    shell   = "none"
  }
}

# 网络分段：records 默认 drop 入站，只放行 web（.10）到 8084 的新连接 + 回程包。
# 参赛者虽然能路由到整个 /24，但直接访问 records 会被这条规则丢弃 —— 「内部服务」
# 的语义由此成立，必须经 web 横向。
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

  rule "allow_records_from_web" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)}/32"]
    destination_ports = ["8084"]
    states            = ["new"]
    verdict           = "accept"
  }
}

check "web_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.web.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # jetty 是容器 main 进程异步启动（约 2s），这里轮询等它起来（最多 300s）。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "web Struts2 服务未就绪"
  }
}

check "records_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.web.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # 从 web 侧访问 records，同时验证内部服务可达 + 防火墙放行 web→8084。
    # -o /dev/null 丢弃响应体，flag 明文不进 check 日志。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 20)}:8084/health && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "records 内部服务不可达（防火墙或服务未就绪）"
  }
}

output "web_ip" {
  value = cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)
}

output "records_ip" {
  value = cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 20)
}
