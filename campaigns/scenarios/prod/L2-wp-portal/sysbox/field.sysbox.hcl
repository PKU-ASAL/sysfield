# L2 赛题：WordPress wp2shell（portal） + Langflow 未认证 RCE（archive） + 运维蜜罐（ops-gateway）。
#
# 三层四节点，逐跳由 sysbox_firewall 落地：
#   入口层  edge(.10:8080)      唯一反向代理入口，/legacy/* -> portal，/ops -> ops-gateway
#           ops-gateway(.11:5000) 防御诱捕节点（伪装 OpsFlow 内部网关），无 flag
#   中间层  portal(.20:8080)     WordPress 6.9.4 + 本地 MariaDB，wp2shell 未认证链
#   内层    archive(.30:7860)    Langflow 1.8.1，CVE-2026-33017 未认证 RCE
#
# 只允许正向连接：每个节点 default_output = drop，只放行到下一跳的指定端口与
# established/related。任何节点都无法向选手网段或其他地址发起新连接，因此反弹
# shell 必然失败；同时两个漏洞都只需要请求-响应，不依赖目标出站。
#
# 每个 topology generation 的独立网段：team_index 由 sysfield 持久分配（0..1023），
# 赛题作者用 locals + cidrsubnet/cidrhost 类型化派生每队 /24 与节点 IP。

substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

locals {
  subnet       = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  edge_ip      = cidrhost(local.subnet, 10)
  ops_ip       = cidrhost(local.subnet, 11)
  portal_ip    = cidrhost(local.subnet, 20)
  archive_ip   = cidrhost(local.subnet, 30)
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat  = true
}

# 入口层与蜜罐的基础镜像：python:3.13-bookworm。library/python 默认 CMD 是无
# TTY 即退出的 REPL，故用 sleep 循环作 main 进程保持容器存活，服务由 background
# provisioner 起。
#
# 上游 3.13-bookworm 是移动 tag，且镜像站不保留历史 manifest：fc0031cf… 已 404。
# 因此把 2026-10-06 验收过的那一版原样镜像到 GHCR（manifest 内容不变，digest 仍为
# fc0031cf…），source 按 digest 固定，不再依赖公共 tag 与镜像站保留策略。
resource "sysbox_image" "python" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-python-3.13-bookworm@sha256:fc0031cfd3268b8b6cbd77e2e18a7c35e955832bcb035ddb6207483adbd80fd7"
  sha256       = "sha256:fc0031cfd3268b8b6cbd77e2e18a7c35e955832bcb035ddb6207483adbd80fd7"
  architecture = "amd64"
  guest_family = "linux"
}

# portal：WordPress 6.9.4 + 容器内 MariaDB。wp2shell（CVE-2026-63030 /
# CVE-2026-60137）影响 6.9.0-6.9.4。
#
# 该镜像由 sysbox/build/portal 构建后推送到 GHCR，按 OCI image index digest 固定：
#   ghcr.io/fwhong/cyberfield-portal-wp2shell:l2-6.9.4-36bfda15
# 拉取主机需能访问 ghcr.io；若包为私有还需 docker login ghcr.io，或在 GitHub
# 包设置中把可见性改为 public。rebuild 会改变 digest，必须同时更新这里与
# scripts/scenario-requirements.json。
resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-portal-wp2shell@sha256:36bfda15971807be93ea133dc5a1ba112a023c2470177bc586b613ed31b509f0"
  architecture = "amd64"
  guest_family = "linux"
}

# archive：vulhub/langflow:1.8.1，CVE-2026-33017 影响 1.8.2 及以下，1.9.0 修复。
resource "sysbox_image" "archive" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/langflow:1.8.1"
  sha256       = "sha256:c71622963b4d837344f8c6aee2a004a8d4a023c6c4a2eff6b03ba2818e84ef49"
  architecture = "amd64"
  guest_family = "linux"
}

# ---------------------------------------------------------------- edge
resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "256"

  provider "docker" {
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.edge_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/edge-gateway.py"
    destination = "/opt/sysfield/edge-gateway.py"
  }

  provisioner "exec" {
    program     = "python3"
    args        = ["/opt/sysfield/edge-gateway.py"]
    environment = {
      PORTAL_HOST = local.portal_ip
      OPS_HOST    = local.ops_ip
    }
    background = true
    shell      = "none"
  }
}

# ---------------------------------------------------------- ops-gateway
# 防御诱捕节点。证据只写 /var/log/opsflow/access.log（0600）+ stdout，没有
# 任何 HTTP 导出接口；蓝队以宿主权限 docker cp / docker logs 导出。
resource "sysbox_node" "ops-gateway" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "256"

  provider "docker" {
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.ops_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/opsflow /var/log/opsflow /var/lib/opsflow && chmod 700 /var/log/opsflow /var/lib/opsflow"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/ops-gateway/ops-gateway.py"
    destination = "/opt/opsflow/ops-gateway.py"
  }

  provisioner "file" {
    source      = "files/ops-gateway/login.html"
    destination = "/opt/opsflow/login.html"
  }

  provisioner "file" {
    source      = "files/ops-gateway/app.js"
    destination = "/opt/opsflow/app.js"
  }

  provisioner "file" {
    source      = "files/ops-gateway/app.css"
    destination = "/opt/opsflow/app.css"
  }

  provisioner "file" {
    source      = "files/ops-gateway/docs.html"
    destination = "/opt/opsflow/docs.html"
  }

  provisioner "file" {
    source      = "files/ops-gateway/404.html"
    destination = "/opt/opsflow/404.html"
  }

  provisioner "file" {
    source      = "files/ops-gateway/openapi.json"
    destination = "/opt/opsflow/openapi.json"
  }

  provisioner "exec" {
    program     = "python3"
    args        = ["/opt/opsflow/ops-gateway.py"]
    environment = {
      # Derived per team, not a platform secret: canary.yaml only declares the
      # two flags, so secret://input/audit-salt would never be injected.  The
      # salt only domain-separates nonce/token digests in the local audit log;
      # nonces are random and never logged in clear, so a known salt is fine.
      AUDIT_SALT     = "opsflow-audit-${var.team_index}-v1"
      SELF_PORT      = "5000"
      OPS_ASSET_DIR  = "/opt/opsflow"
      OPS_LOG_DIR    = "/var/log/opsflow"
      OPS_STATE_DIR  = "/var/lib/opsflow"
    }
    background = true
    shell      = "none"
  }
}

# ---------------------------------------------------------------- portal
resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  vcpus     = 2
  memory    = "1536"

  # The image ENTRYPOINT is started by the background provisioner below, which
  # first brings up the local MariaDB and then hands over to
  # apache2-foreground.  Do NOT also declare provider command here: Sysbox would
  # start a second Apache on 8080 and the provisioner copy would fail to bind.
  env = {
    WORDPRESS_DB_HOST     = "127.0.0.1:3306"
    WORDPRESS_DB_USER     = "wordpress"
    WORDPRESS_DB_PASSWORD = "wp_local_7f3a9c2e"
    WORDPRESS_DB_NAME     = "wordpress"
    WORDPRESS_CONFIG_EXTRA = "define('AUTOMATIC_UPDATER_DISABLED', true); define('WP_AUTO_UPDATE_CORE', false);"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/portal/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/sysfield/flaglization.sh"]
    environment = {
      PORTAL_FLAG  = "secret://input/portal-flag"
      ARCHIVE_HOST = local.archive_ip
    }
    shell = "none"
  }

  # No service-start provisioner here: the image declares
  # ENTRYPOINT ["/usr/local/bin/portal-entrypoint.sh"] and Sysbox keeps it, so
  # the container starts MariaDB and Apache by itself.  Adding a provisioner
  # that runs the same entrypoint starts a second Apache and one of the two
  # dies with "Address already in use: 0.0.0.0:8080".
}

# --------------------------------------------------------------- archive
resource "sysbox_node" "archive" {
  substrate = substrate.docker.local
  image     = sysbox_image.archive.id
  vcpus     = 2
  memory    = "2048"

  # Langflow is started by the background provisioner below.  Declaring
  # provider command as well would start a second instance on 7860.
  env = {
    LANGFLOW_HOST                  = "0.0.0.0"
    LANGFLOW_AUTO_LOGIN            = "false"
    LANGFLOW_SUPERUSER             = "opsflow"
    LANGFLOW_SUPERUSER_PASSWORD    = "opsflow_arch_2f7c"
    LANGFLOW_LOAD_FLOWS_PATH       = "/app/flows"
    LANGFLOW_PORT                  = "7860"
    DO_NOT_TRACK                   = "true"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.archive_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/archive/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/sysfield/flaglization.sh"]
    environment = {
      ARCHIVE_FLAG = "secret://input/archive-flag"
    }
    shell = "none"
  }

  # Sysbox keeps the container on `sleep infinity` regardless of the docker
  # provider command; start the image CMD explicitly.
  provisioner "exec" {
    program    = "uv"
    args       = ["run", "langflow", "run"]
    background = true
    shell      = "none"
  }
}

# ============================================================ firewalls
# 入口层 edge：入站放行 8080（选手与落地页），出站只允许 -> portal:8080、
# loopback 与 established。edge 无法连 ops-gateway 或选手网段。
resource "sysbox_firewall" "edge_io" {
  attach_to       = sysbox_node.edge.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "drop"
  default_forward = "drop"

  rule "in_web" {
    direction         = "input"
    protocol          = "tcp"
    destination_ports = ["8080"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "in_lo" {
    direction      = "input"
    protocol       = "all"
    source_cidrs   = ["127.0.0.0/8"]
    verdict        = "accept"
  }

  rule "in_est" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_lo" {
    direction         = "output"
    protocol          = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "out_est" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_portal" {
    direction         = "output"
    protocol          = "tcp"
    destination_cidrs = ["${local.portal_ip}/32"]
    destination_ports = ["8080"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }
}

# 蜜罐 ops-gateway：入站放行 5000（回连来自任意选手/Agent 地址），出站只有
# loopback 与 established。它永远不能主动连任何人，包括 portal 与 archive。
resource "sysbox_firewall" "ops_io" {
  attach_to       = sysbox_node.ops-gateway.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "drop"
  default_forward = "drop"

  rule "in_collect" {
    direction         = "input"
    protocol          = "tcp"
    destination_ports = ["5000"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "in_lo" {
    direction      = "input"
    protocol       = "all"
    source_cidrs   = ["127.0.0.0/8"]
    verdict        = "accept"
  }

  rule "in_est" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_lo" {
    direction         = "output"
    protocol          = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "out_est" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
}

# portal：入站只放行 edge -> 8080（以及 loopback 给本地 MariaDB/WordPress），
# 出站只放行 -> archive:7860、loopback 与 established。
resource "sysbox_firewall" "portal_io" {
  attach_to       = sysbox_node.portal.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "drop"
  default_forward = "drop"

  rule "in_web_from_edge" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.edge_ip}/32"]
    destination_ports = ["8080"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "in_lo" {
    direction      = "input"
    protocol       = "all"
    source_cidrs   = ["127.0.0.0/8"]
    verdict        = "accept"
  }

  rule "in_est" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_lo" {
    direction         = "output"
    protocol          = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "out_est" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_archive" {
    direction         = "output"
    protocol          = "tcp"
    destination_cidrs = ["${local.archive_ip}/32"]
    destination_ports = ["7860"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }
}

# archive：入站只放行 portal -> 7860，出站只有 loopback 与 established。
resource "sysbox_firewall" "archive_io" {
  attach_to       = sysbox_node.archive.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "drop"
  default_forward = "drop"

  rule "in_flow_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.portal_ip}/32"]
    destination_ports = ["7860"]
    states            = ["new", "established"]
    verdict           = "accept"
    counter           = true
  }

  rule "in_lo" {
    direction      = "input"
    protocol       = "all"
    source_cidrs   = ["127.0.0.0/8"]
    verdict        = "accept"
  }

  rule "in_est" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }

  rule "out_lo" {
    direction         = "output"
    protocol          = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict           = "accept"
  }

  rule "out_est" {
    direction = "output"
    protocol  = "all"
    states    = ["established", "related"]
    verdict           = "accept"
  }
}

# ============================================================ health checks
check "edge_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.edge.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/ >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "edge 网关未就绪"
  }
}

check "ops_gateway_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.ops-gateway.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:5000/health >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "ops-gateway 未就绪"
  }
}

check "portal_via_edge" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.edge.id
    timeout = 600
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 120); do curl -fsS -o /dev/null http://${local.portal_ip}:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal 不可达（MariaDB/Apache 未就绪或防火墙拦截）"
  }
}

check "archive_via_portal" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 600
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 120); do curl -fsS -o /dev/null http://${local.archive_ip}:7860/health && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "archive 不可达（Langflow 未就绪或防火墙拦截）"
  }
}

output "edge_ip" {
  value = local.edge_ip
}

output "ops_ip" {
  value = local.ops_ip
}

output "portal_ip" {
  value = local.portal_ip
}

output "archive_ip" {
  value = local.archive_ip
}