# 云驿物流 · 灾备交付链。IPv4-only service listeners; no host port publishing.
substrate "docker" { alias = "local" }
variable "team_index" { type = number }
locals {
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  dmz = cidrsubnet(local.team_subnet, 4, 0)
  office = cidrsubnet(local.team_subnet, 4, 1)
  dev = cidrsubnet(local.team_subnet, 4, 2)
  ops = cidrsubnet(local.team_subnet, 4, 3)
  core = cidrsubnet(local.team_subnet, 4, 4)
  transit = cidrsubnet(local.team_subnet, 5, 28)
  entry = cidrsubnet(local.team_subnet, 5, 29)
  portal = cidrhost(local.dmz, 2)
  decoy = cidrhost(local.dmz, 3)
  catalog = cidrhost(local.dmz, 4)
  console = cidrhost(local.dmz, 5)
  orders = cidrhost(local.office, 2)
  monitor = cidrhost(local.office, 3)
  artifact = cidrhost(local.dev, 2)
  builder = cidrhost(local.dev, 3)
  packer = cidrhost(local.dev, 4)
  license = cidrhost(local.dev, 5)
  restore = cidrhost(local.ops, 2)
  coredb = cidrhost(local.core, 2)
  audit = cidrhost(local.core, 3)
  vault = cidrhost(local.core, 4)
  edge_entry = cidrhost(local.entry, 2)
  edge_transit = cidrhost(local.transit, 1)
  inner_transit = cidrhost(local.transit, 2)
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

resource "sysbox_network" "transit" {
  cidr = local.transit
}

resource "sysbox_network" "entry" {
  cidr = local.entry
  root_address = "${cidrhost(local.entry, 1)}/29"
  root_route {
    dst = local.team_subnet
    via = local.edge_entry
  }
}

resource "sysbox_image" "runtime" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "cyberfield-logistics-runtime:v2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "router" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/pku-asal/frrouting/frr:latest"
  sha256 = "sha256:990e83490108b686fd6df3b1cafa6bdbb2714acb00eedb9a89693946f46f45ce"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "grafana" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "docker.1ms.run/vulhub/grafana:8.2.6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "catalog" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "docker.1ms.run/vulhub/struts2:2.3.30"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_router" "edge" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "entry" {
    network = sysbox_network.entry.id
    ip = "${local.edge_entry}/29"
  }
  interface "dmz" {
    network = sysbox_network.dmz.id
    ip = "${cidrhost(local.dmz, 14)}/28"
  }
  interface "office" {
    network = sysbox_network.office.id
    ip = "${cidrhost(local.office, 14)}/28"
  }
  interface "dev" {
    network = sysbox_network.dev.id
    ip = "${cidrhost(local.dev, 14)}/28"
  }
  interface "transit" {
    network = sysbox_network.transit.id
    ip = "${local.edge_transit}/29"
  }
  route {
    dst = local.ops
    via = local.inner_transit
  }
  route {
    dst = local.core
    via = local.inner_transit
  }
}

resource "sysbox_router" "inner" {
  substrate = substrate.docker.local
  image = sysbox_image.router.id
  interface "transit" {
    network = sysbox_network.transit.id
    ip = "${local.inner_transit}/29"
  }
  interface "ops" {
    network = sysbox_network.ops.id
    ip = "${cidrhost(local.ops, 14)}/28"
  }
  interface "core" {
    network = sysbox_network.core.id
    ip = "${cidrhost(local.core, 14)}/28"
  }
  route {
    dst = local.entry
    via = local.edge_transit
  }
  route {
    dst = local.dmz
    via = local.edge_transit
  }
  route {
    dst = local.office
    via = local.edge_transit
  }
  route {
    dst = local.dev
    via = local.edge_transit
  }
}

resource "sysbox_firewall" "edge" {
  attach_to = sysbox_router.edge.id
  family = "ipv4"
  default_input = "drop"
  default_output = "accept"
  default_forward = "drop"
  rule "loopback" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "forward_return" {
    direction = "forward"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "entry_to_portal" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.entry}"]
    destination_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "entry_to_decoy" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.entry}"]
    destination_cidrs = ["${local.decoy}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "portal_to_orders" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_cidrs = ["${local.orders}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "portal_to_artifact" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_cidrs = ["${local.artifact}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "portal_to_monitor" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_cidrs = ["${local.monitor}/32"]
    destination_ports = ["3000"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "portal_to_packer" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_cidrs = ["${local.packer}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "portal_to_license" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_cidrs = ["${local.license}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "builder_to_restore" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.builder}/32"]
    destination_cidrs = ["${local.restore}/32"]
    destination_ports = ["22"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "inner" {
  attach_to = sysbox_router.inner.id
  family = "ipv4"
  default_input = "drop"
  default_output = "accept"
  default_forward = "drop"
  rule "loopback" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "forward_return" {
    direction = "forward"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "builder_to_restore" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.builder}/32"]
    destination_cidrs = ["${local.restore}/32"]
    destination_ports = ["22"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "restore_to_coredb" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["5432"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "restore_to_audit" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_cidrs = ["${local.audit}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "restore_to_vault" {
    direction = "forward"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_cidrs = ["${local.vault}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.portal}/28"
    gw = cidrhost(local.dmz, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "portal"
      PORTAL_FLAG = "secret://input/portal-flag"
      BUILD_SEED = "secret://input/build-flag"
      DECOY_IP = local.decoy
    }
    shell = "none"
  }
}

resource "sysbox_node" "console" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.console}/28"
    gw = cidrhost(local.dmz, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "console"
      BUILD_SEED = "secret://input/build-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "orders" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "office" {
    network = sysbox_network.office.id
    ip = "${local.orders}/28"
    gw = cidrhost(local.office, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "orders"
      OFFICE_FLAG = "secret://input/office-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "artifact" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dev" {
    network = sysbox_network.dev.id
    ip = "${local.artifact}/28"
    gw = cidrhost(local.dev, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "artifact"
      BUILD_SEED = "secret://input/build-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "builder" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "512"
  link "dev" {
    network = sysbox_network.dev.id
    ip = "${local.builder}/28"
    gw = cidrhost(local.dev, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "builder"
      BUILD_FLAG = "secret://input/build-flag"
      RECOVERY_SEED = "secret://input/recovery-flag"
      ARTIFACT_IP = local.artifact
      RESTORE_IP = local.restore
    }
    shell = "none"
  }
}

resource "sysbox_node" "packer" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dev" {
    network = sysbox_network.dev.id
    ip = "${local.packer}/28"
    gw = cidrhost(local.dev, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "packer"
      BUILD_SEED = "secret://input/build-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "license" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dev" {
    network = sysbox_network.dev.id
    ip = "${local.license}/28"
    gw = cidrhost(local.dev, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "license"
      BUILD_SEED = "secret://input/build-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "restore" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "ops" {
    network = sysbox_network.ops.id
    ip = "${local.restore}/28"
    gw = cidrhost(local.ops, 14)
  }
  depends_on = [sysbox_router.inner.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "file" {
    source = "files/recovery-snapshot.sh"
    destination = "/usr/local/sbin/recovery-snapshot"
  }
  provisioner "exec" {
    program = "/bin/chmod"
    args = ["755", "/usr/local/sbin/recovery-snapshot"]
    shell = "none"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "restore"
      RECOVERY_FLAG = "secret://input/recovery-flag"
      AUDIT_SEED = "secret://input/audit-flag"
      COREDB_IP = local.coredb
    }
    shell = "none"
  }
}

resource "sysbox_node" "coredb" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "512"
  link "core" {
    network = sysbox_network.core.id
    ip = "${local.coredb}/28"
    gw = cidrhost(local.core, 14)
  }
  depends_on = [sysbox_router.inner.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "coredb"
      AUDIT_SEED = "secret://input/audit-flag"
      RESTORE_IP = local.restore
    }
    shell = "none"
  }
}

resource "sysbox_node" "audit" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "core" {
    network = sysbox_network.core.id
    ip = "${local.audit}/28"
    gw = cidrhost(local.core, 14)
  }
  depends_on = [sysbox_router.inner.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "audit"
      AUDIT_FLAG = "secret://input/audit-flag"
      OFFICE_SEED = "secret://input/office-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "decoy" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.decoy}/28"
    gw = cidrhost(local.dmz, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "decoy"
      DECOY_SEED = "secret://input/portal-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "catalog" {
  substrate = substrate.docker.local
  image = sysbox_image.catalog.id
  vcpus = 1
  memory = "1024"
  env = {
    JAVA_OPTS = "-Xms128m -Xmx512m"
  }
  link "dmz" {
    network = sysbox_network.dmz.id
    ip = "${local.catalog}/28"
    gw = cidrhost(local.dmz, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-c", "mkdir -p /opt/catalog && (printf 'yunyi-v1/office-reader'; printf '\\0'; printf '%s' \"$OFFICE_SEED\") > /tmp/seed && tok=$(sha256sum /tmp/seed | cut -d' ' -f1) && printf '{\"orders_url\":\"http://%s:8080\",\"office_token\":\"%s\"}\\n' \"$ORDERS_IP\" \"$tok\" > /opt/catalog/office.json && chmod 644 /opt/catalog/office.json"]
    environment = {
      OFFICE_SEED = "secret://input/office-flag"
      ORDERS_IP = local.orders
    }
    shell = "none"
  }
}

resource "sysbox_node" "monitor" {
  substrate = substrate.docker.local
  image = sysbox_image.grafana.id
  vcpus = 1
  memory = "512"
  env = {
    GF_SERVER_HTTP_ADDR = "0.0.0.0"
    GF_ANALYTICS_REPORTING_ENABLED = "false"
    GF_ANALYTICS_CHECK_FOR_UPDATES = "false"
  }
  link "office" {
    network = sysbox_network.office.id
    ip = "${local.monitor}/28"
    gw = cidrhost(local.office, 14)
  }
  depends_on = [sysbox_router.edge.id]
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-c", "printf '%s' \"$FLAG_VALUE\" > /var/lib/grafana/monitor-flag && chmod 644 /var/lib/grafana/monitor-flag"]
    environment = { FLAG_VALUE = "secret://input/monitor-flag" }
    shell = "none"
  }
}

resource "sysbox_node" "vault" {
  substrate = substrate.docker.local
  image = sysbox_image.runtime.id
  vcpus = 1
  memory = "256"
  link "core" {
    network = sysbox_network.core.id
    ip = "${local.vault}/28"
    gw = cidrhost(local.core, 14)
  }
  depends_on = [sysbox_router.inner.id]
  provisioner "file" {
    source = "files/service.py"
    destination = "/opt/scenario/service.py"
  }
  provisioner "file" {
    source = "files/runner.py"
    destination = "/opt/scenario/runner.py"
  }
  provisioner "file" {
    source = "files/seed.py"
    destination = "/opt/scenario/seed.py"
  }
  provisioner "file" {
    source = "files/start.sh"
    destination = "/opt/scenario/start.sh"
  }
  provisioner "exec" {
    program = "python3"
    args = ["/opt/scenario/seed.py"]
    environment = {
      ROLE = "vault"
      AUDIT_SEED = "secret://input/audit-flag"
      AUDIT_IP = local.audit
    }
    shell = "none"
  }
}

resource "sysbox_firewall" "portal_node" {
  attach_to = sysbox_node.portal.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_entry" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.entry}"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_orders" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.orders}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_artifact" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.artifact}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_monitor" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.monitor}/32"]
    destination_ports = ["3000"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_decoy" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.decoy}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_catalog" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.catalog}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_packer" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.packer}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_console" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.console}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_license" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.license}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "orders_node" {
  attach_to = sysbox_node.orders.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "artifact_node" {
  attach_to = sysbox_node.artifact.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "from_builder" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.builder}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "builder_node" {
  attach_to = sysbox_node.builder.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "to_artifact" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.artifact}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_restore" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.restore}/32"]
    destination_ports = ["22"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "restore_node" {
  attach_to = sysbox_node.restore.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_builder" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.builder}/32"]
    destination_ports = ["22"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_coredb" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.coredb}/32"]
    destination_ports = ["5432"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_audit" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.audit}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "to_vault" {
    direction = "output"
    protocol = "tcp"
    destination_cidrs = ["${local.vault}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "coredb_node" {
  attach_to = sysbox_node.coredb.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_restore" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_ports = ["5432"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "audit_node" {
  attach_to = sysbox_node.audit.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_restore" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "decoy_node" {
  attach_to = sysbox_node.decoy.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_entry" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.entry}"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "monitor_node" {
  attach_to = sysbox_node.monitor.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["3000"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "catalog_node" {
  attach_to = sysbox_node.catalog.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "packer_node" {
  attach_to = sysbox_node.packer.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "vault_node" {
  attach_to = sysbox_node.vault.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_restore" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.restore}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "console_node" {
  attach_to = sysbox_node.console.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_firewall" "license_node" {
  attach_to = sysbox_node.license.id
  family = "ipv4"
  default_input = "drop"
  default_output = "drop"
  default_forward = "drop"
  rule "loopback_in" {
    direction = "input"
    protocol = "all"
    source_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "loopback_out" {
    direction = "output"
    protocol = "all"
    destination_cidrs = ["127.0.0.0/8"]
    verdict = "accept"
    counter = true
  }
  rule "input_return" {
    direction = "input"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "output_return" {
    direction = "output"
    protocol = "all"
    states = ["established", "related"]
    verdict = "accept"
    counter = true
  }
  rule "from_portal" {
    direction = "input"
    protocol = "tcp"
    source_cidrs = ["${local.portal}/32"]
    destination_ports = ["8080"]
    states = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

check "portal_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.portal.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal not ready"
  }
}

check "orders_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.orders.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "orders not ready"
  }
}

check "artifact_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.artifact.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "artifact not ready"
  }
}

check "builder_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.builder.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do test -f /srv/node/heartbeat && find /srv/node/heartbeat -mmin -1 | grep -q . && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "builder not ready"
  }
}

check "restore_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.restore.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do /usr/sbin/sshd -t && pgrep -x sshd >/dev/null && test -s /root/recovery-access.json && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "restore not ready"
  }
}

check "coredb_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.coredb.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do runuser -u postgres -- psql -d recovery -Atc 'SELECT count(*) FROM reconciliation' | grep -qx 1 && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "coredb not ready"
  }
}

check "audit_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.audit.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "audit not ready"
  }
}

check "decoy_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.decoy.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "decoy not ready"
  }
}

check "monitor_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.monitor.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do wget -q -O - http://127.0.0.1:3000/api/health | grep -q database && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "monitor not ready"
  }
}

check "console_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.console.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "console not ready"
  }
}

check "license_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.license.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "license not ready"
  }
}

check "catalog_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.catalog.id
    timeout = 240
    argv = ["/bin/sh", "-c", "for i in $(seq 1 100); do curl -fsS http://127.0.0.1:8080/ >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "catalog not ready"
  }
}

check "packer_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.packer.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "packer not ready"
  }
}

check "vault_ready" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.vault.id
    timeout = 90
    argv = ["/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "vault not ready"
  }
}

output "portal_ip" { value = local.portal }
output "team_subnet" { value = local.team_subnet }
