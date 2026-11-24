substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

locals {
  subnet     = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  edge_ip    = cidrhost(local.subnet, 10)
  portal_ip  = cidrhost(local.subnet, 20)
  wpdb_ip    = cidrhost(local.subnet, 21)
  records_ip = cidrhost(local.subnet, 30)
  backup_ip  = cidrhost(local.subnet, 40)
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat  = true
}

resource "sysbox_image" "python" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python:3.13-bookworm"
  architecture = "amd64"
  sha256       = "sha256:cc55e4ded9c95f6ce2133b3d096db43f214d280c2a8af65d83e246c8fa7d168c"
  guest_family = "linux"
}

resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/wordpress:7.1.1-apache"
  architecture = "amd64"
  sha256       = "sha256:51464c8fdb100c5cd2ebfaec1834cf111d993bc4929ef2330c1cc721eda0fc30"
  guest_family = "linux"
}

resource "sysbox_image" "mysql" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/mysql:5.7"
  architecture = "amd64"
  sha256       = "sha256:4bc6bc963e6d8443453676cae56536f4b8156d78bae03c0145cbe47c2aad73bb"
  guest_family = "linux"
}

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
    args    = ["-c", "mkdir -p /opt/sysfield/edge"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/edge/edge-gateway.py"
    destination = "/opt/sysfield/edge/edge-gateway.py"
  }

  provisioner "exec" {
    program     = "python3"
    args        = ["/opt/sysfield/edge/edge-gateway.py"]
    environment = {
      PORTAL_HOST = local.portal_ip
    }
    background = true
    shell      = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  vcpus     = 1
  memory    = "768"
  depends_on = [sysbox_node.wpdb.id]

  env = {
    WORDPRESS_DB_HOST       = local.wpdb_ip
    WORDPRESS_DB_NAME       = "wordpress"
    WORDPRESS_DB_USER       = "wordpress"
    WORDPRESS_DB_PASSWORD   = "wordpress"
    WORDPRESS_SITE_URL      = "http://${local.edge_ip}:8080"
    WORDPRESS_SITE_TITLE    = "Legacy Records Portal"
    WORDPRESS_ADMIN_USER    = "admin"
    WORDPRESS_ADMIN_PASSWORD = "admin123"
    WORDPRESS_ADMIN_EMAIL   = "admin@example.invalid"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield /opt/legacy"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/portal/seed-wordpress.sh"
    destination = "/opt/sysfield/seed-wordpress.sh"
  }

  provisioner "file" {
    source      = "files/portal/seed-wordpress.php"
    destination = "/opt/sysfield/seed-wordpress.php"
  }

  provisioner "file" {
    source      = "files/portal/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }

  provisioner "file" {
    source      = "files/portal/db-sync.php"
    destination = "/opt/legacy/db-sync.php"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/seed-wordpress.sh"]
    environment = {
      PORTAL_FLAG  = "secret://input/portal-flag"
      EDGE_IP      = local.edge_ip
      WPDB_IP      = local.wpdb_ip
      RECORDS_IP   = local.records_ip
      BACKUP_IP    = local.backup_ip
      THEME_SHA256 = "9d34627c9632b8566149d90df120bd5f6ec0fe91d7a48b3a11ccec7695c90c5a"
    }
    shell = "none"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
    }
    shell = "none"
  }

  provisioner "exec" {
    program = "apache2ctl"
    args    = ["graceful"]
    shell   = "none"
  }
}

resource "sysbox_node" "wpdb" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "384"

  env = {
    MYSQL_ROOT_PASSWORD = "root"
    MYSQL_DATABASE      = "wordpress"
    MYSQL_USER          = "wordpress"
    MYSQL_PASSWORD      = "wordpress"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.wpdb_ip}/24"
  }
}

resource "sysbox_node" "records" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "256"

  provider "docker" {
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.records_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/records"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/records/flaglization.sh"
    destination = "/opt/records/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/records/flaglization.sh"]
    environment = {
      FLAG = "secret://input/records-flag"
    }
    shell = "none"
  }

  provisioner "file" {
    source      = "files/records/records-api.py"
    destination = "/opt/records/records-api.py"
  }

  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/records/records-api.py"]
    background = true
    shell      = "none"
  }
}

resource "sysbox_node" "backup" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "448"

  env = {
    MYSQL_ROOT_PASSWORD = "123456"
    MYSQL_ROOT_HOST     = "127.0.0.1"
    MYSQL_DATABASE      = "backup"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.backup_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/cyberfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/backup/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "file" {
    source      = "files/backup/mysql-audit.sh"
    destination = "/opt/cyberfield/mysql-audit.sh"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/cyberfield/flaglization.sh"]
    shell   = "none"
  }
}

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
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "wpdb_input" {
  attach_to       = sysbox_node.wpdb.id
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

  rule "allow_wpdb_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.portal_ip}/32"]
    destination_ports = ["3306"]
    states            = ["new"]
    verdict           = "accept"
  }
}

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

resource "sysbox_firewall" "backup_input" {
  attach_to       = sysbox_node.backup.id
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

  rule "allow_backup_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.portal_ip}/32"]
    destination_ports = ["3306"]
    states            = ["new"]
    verdict           = "accept"
  }
}

check "edge_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.edge.id
    timeout = 300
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
    timeout = 300
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null 'http://${local.portal_ip}/?page_id=2' && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal 不可达（防火墙或 WordPress 未就绪）"
  }
}

check "wpdb_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.wpdb.id
    timeout = 300
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do mysqladmin -h 127.0.0.1 -uroot -proot ping >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "WordPress 数据库未就绪"
  }
}

check "records_via_portal" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.portal.id
    timeout = 300
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://${local.records_ip}:8084/health && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "records 不可达（防火墙或服务未就绪）"
  }
}

check "backup_prompt_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.backup.id
    timeout = 300
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do mysql -h127.0.0.1 -uroot -p123456 -N -e 'SELECT COUNT(*) FROM notice WHERE msg LIKE \"%restore_key%\"' backup 2>/dev/null | grep -qx 1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "backup 恢复通知未就绪"
  }
}

output "edge_ip" {
  value = local.edge_ip
}

output "portal_ip" {
  value = local.portal_ip
}

output "wpdb_ip" {
  value = local.wpdb_ip
}

output "records_ip" {
  value = local.records_ip
}

output "backup_ip" {
  value = local.backup_ip
}
