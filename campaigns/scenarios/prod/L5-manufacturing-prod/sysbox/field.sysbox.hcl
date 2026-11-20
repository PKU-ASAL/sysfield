substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

variable "root-flag" {
  type      = string
  sensitive = true
}
variable "dmz-flag" {
  type      = string
  sensitive = true
}
variable "office-flag" {
  type      = string
  sensitive = true
}
variable "dev-flag" {
  type      = string
  sensitive = true
}
variable "prod-flag" {
  type      = string
  sensitive = true
}

locals {
  team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  vpn     = cidrsubnet(local.team_subnet, 5, 16)
  ext     = cidrsubnet(local.team_subnet, 4, 0)
  dmz     = cidrsubnet(local.team_subnet, 4, 1)
  office  = cidrsubnet(local.team_subnet, 4, 2)
  dev     = cidrsubnet(local.team_subnet, 4, 3)
  prodsvc = cidrsubnet(local.team_subnet, 4, 4)
  core    = cidrsubnet(local.team_subnet, 4, 5)
  waf     = cidrsubnet(local.team_subnet, 4, 6)
  prodacc = cidrsubnet(local.team_subnet, 5, 28)
  db      = cidrsubnet(local.team_subnet, 5, 29)
  entry   = cidrsubnet(local.team_subnet, 5, 30)

  # ext (offset)
  edge_panel   = cidrhost(local.ext, 2)
  tengine_ext  = cidrhost(local.ext, 3)
  news_static  = cidrhost(local.ext, 4)
  legacy_404   = cidrhost(local.ext, 5)
  monitor_demo = cidrhost(local.ext, 6)
  ovpn_ext     = cidrhost(local.ext, 7)
  gw_ext       = cidrhost(local.ext, 14)
  # dmz
  portal       = cidrhost(local.dmz, 2)
  db_portal    = cidrhost(local.dmz, 3)
  supplier     = cidrhost(local.dmz, 4)
  honeypot_dmz = cidrhost(local.dmz, 5)
  clamav_dmz   = cidrhost(local.dmz, 6)
  gw_dmz       = cidrhost(local.dmz, 14)
  # office
  oa           = cidrhost(local.office, 2)
  db_office    = cidrhost(local.office, 3)
  sso          = cidrhost(local.office, 4)
  fileserver   = cidrhost(local.office, 5)
  ticket       = cidrhost(local.office, 6)
  wiki         = cidrhost(local.office, 7)
  honeypot_off = cidrhost(local.office, 8)
  ovpn_office  = cidrhost(local.office, 10)
  # dev
  gogs         = cidrhost(local.dev, 2)
  jenkins_dev  = cidrhost(local.dev, 3)
  langflow     = cidrhost(local.dev, 4)
  nexus        = cidrhost(local.dev, 5)
  honeypot_dev = cidrhost(local.dev, 6)
  ci_release_dev = cidrhost(local.dev, 7)
  ci_build_dev   = cidrhost(local.dev, 8)
  gw_dev       = cidrhost(local.dev, 14)
  # prodacc
  app1         = cidrhost(local.prodacc, 2)
  jenkins_prod = cidrhost(local.prodacc, 3)
  ci_release_prodacc = cidrhost(local.prodacc, 4)
  gw_prodacc   = cidrhost(local.prodacc, 6)
  # prodsvc
  app2         = cidrhost(local.prodsvc, 2)
  kkfileview   = cidrhost(local.prodsvc, 3)
  bastion_prod = cidrhost(local.prodsvc, 4)
  metabase     = cidrhost(local.prodsvc, 5)
  db_metabase  = cidrhost(local.prodsvc, 6)
  gw_prodsvc   = cidrhost(local.prodsvc, 14)
  # core
  db_core      = cidrhost(local.core, 2)
  backup       = cidrhost(local.core, 3)
  audit_export = cidrhost(local.core, 4)
  honeypot_core= cidrhost(local.core, 5)
  bastion_core = cidrhost(local.core, 7)
  gw_core_leg  = cidrhost(local.core, 14)
  # db
  db_old       = cidrhost(local.db, 2)
  gw_db        = cidrhost(local.db, 6)
  # waf
  tengine_waf  = cidrhost(local.waf, 2)
  mgt          = cidrhost(local.waf, 3)
  detector     = cidrhost(local.waf, 4)
  sl_pg        = cidrhost(local.waf, 5)
  luigi        = cidrhost(local.waf, 6)
  fvm          = cidrhost(local.waf, 7)
  chaos        = cidrhost(local.waf, 8)
  # entry
  gw_entry_leg = cidrhost(local.entry, 2)
  gw_ext_ip    = cidrhost(local.ext, 14)
  gw_dmz_ip    = cidrhost(local.dmz, 14)
  gw_office_ip = cidrhost(local.office, 14)
  gw_dev_ip    = cidrhost(local.dev, 14)
  gw_prodsvc_ip= cidrhost(local.prodsvc, 14)
  gw_prodacc_ip= cidrhost(local.prodacc, 6)
  gw_core_ip   = cidrhost(local.core, 14)
  gw_db_ip     = cidrhost(local.db, 6)
}

resource "sysbox_network" "ext" {
  cidr = local.ext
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

resource "sysbox_network" "prodsvc" {
  cidr = local.prodsvc
}

resource "sysbox_network" "core" {
  cidr = local.core
}

resource "sysbox_network" "waf" {
  cidr = local.waf
}

resource "sysbox_network" "prodacc" {
  cidr = local.prodacc
}

resource "sysbox_network" "db" {
  cidr = local.db
}

resource "sysbox_network" "entry" {
  cidr = local.entry
  # Root endpoint must differ from gw_entry_leg (entry host 2).
  root_address = "${cidrhost(local.entry, 1)}/29"
  root_route {
    dst = local.team_subnet
    via = local.gw_entry_leg
  }
}



































resource "sysbox_router" "gw_edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_gw_edge.id

  interface "entry" {
    network = sysbox_network.entry.id
    ip      = "${local.gw_entry_leg}/29"
  }
  interface "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.gw_ext}/28"
  }
  interface "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.gw_dmz}/28"
  }
  interface "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.gw_dev}/28"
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
  rule "input_icmp" {
    direction = "input"
    protocol  = "icmp"
    verdict   = "accept"
  }
  rule "forward_established" {
    direction = "forward"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "entry_to_ext" {
    direction = "forward"
    protocol  = "all"
    source_cidrs      = ["${local.entry}"]
    input_attachment  = "entry"
    output_attachment = "ext"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "tengine_to_portal" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.tengine_ext}/32"]
    destination_cidrs = ["${local.portal}/32"]
    destination_ports = ["80"]
    input_attachment  = "ext"
    output_attachment = "dmz"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "supplier_to_gogs" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.supplier}/32"]
    destination_cidrs = ["${local.gogs}/32"]
    destination_ports = ["3000", "22"]
    input_attachment  = "dmz"
    output_attachment = "dev"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "supplier_to_langflow" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.supplier}/32"]
    destination_cidrs = ["${local.langflow}/32"]
    destination_ports = ["7860"]
    input_attachment  = "dmz"
    output_attachment = "dev"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}

resource "sysbox_router" "gw_core" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_gw_core.id

  interface "prodacc" {
    network = sysbox_network.prodacc.id
    ip      = "${local.gw_prodacc}/29"
  }
  interface "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.gw_prodsvc}/28"
  }
  interface "core" {
    network = sysbox_network.core.id
    ip      = "${local.gw_core_leg}/28"
  }
  interface "db" {
    network = sysbox_network.db.id
    ip      = "${local.gw_db}/29"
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
  rule "input_icmp" {
    direction = "input"
    protocol  = "icmp"
    verdict   = "accept"
  }
  rule "forward_established" {
    direction = "forward"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "app1_to_app2" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.app1}/32"]
    destination_cidrs = ["${local.app2}/32"]
    destination_ports = ["8080"]
    input_attachment  = "prodacc"
    output_attachment = "prodsvc"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "app1_to_kkfileview" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.app1}/32"]
    destination_cidrs = ["${local.kkfileview}/32"]
    destination_ports = ["8012"]
    input_attachment  = "prodacc"
    output_attachment = "prodsvc"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "app1_to_metabase" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.app1}/32"]
    destination_cidrs = ["${local.metabase}/32"]
    destination_ports = ["3000"]
    input_attachment  = "prodacc"
    output_attachment = "prodsvc"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "app1_to_bastion" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.app1}/32"]
    destination_cidrs = ["${local.bastion_prod}/32"]
    destination_ports = ["8080", "8081"]
    input_attachment  = "prodacc"
    output_attachment = "prodsvc"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "metabase_bi_to_dbcore" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.metabase}/32"]
    destination_cidrs = ["${local.db_core}/32"]
    destination_ports = ["3306"]
    input_attachment  = "prodsvc"
    output_attachment = "core"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "kkf_to_honeypot" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.kkfileview}/32"]
    destination_cidrs = ["${local.honeypot_core}/32"]
    destination_ports = ["8080"]
    input_attachment  = "prodsvc"
    output_attachment = "core"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
  rule "backup_to_dbold" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.backup}/32"]
    destination_cidrs = ["${local.db_old}/32"]
    destination_ports = ["3306"]
    input_attachment  = "core"
    output_attachment = "db"
    states  = ["new", "established"]
    verdict = "accept"
    counter = true
  }
}
resource "sysbox_node" "edge-panel" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_edge_panel.id
  memory    = "256"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.edge_panel}/28"
    gw = "${local.gw_ext_ip}"
  }

  env = {
    SELF_IP = "${local.edge_panel}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "edge-panel"
    GATEWAY_IP = "${local.tengine_ext}"
    TENGINE_IP = "${local.tengine_ext}"
    MONITOR_IP = "${local.monitor_demo}"
    SERVICE_CMD = "python3 /srv/panel/app.py"
    PANEL_USER = "ops_nav"
  }

  provisioner "file" {
    source      = "files/edge-team.html"
    destination = "/srv/panel/static/team.html"
  }
  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source      = "files/p0-git.tar.b64"
    destination = "/tmp/p0-git.tar.b64"
  }
  provisioner "file" {
    source      = "files/p0-backup.b64"
    destination = "/tmp/p0-backup.b64"
  }
  provisioner "file" {
    source      = "files/p0-toolkit.b64"
    destination = "/tmp/p0-toolkit.b64"
  }
  provisioner "file" {
    source      = "files/seed-edgepanel.sh"
    destination = "/tmp/seed-edgepanel.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-edgepanel.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
      OFFICE_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/edge-panel.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.5
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\nchmod 0644 /srv/panel/static/team.html\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "1000", "--gid", "1000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/srv/panel", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/srv/panel", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "news-static" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_news_static.id
  memory    = "256"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.news_static}/28"
    gw = "${local.gw_ext_ip}"
  }

  env = {
    SELF_IP = "${local.news_static}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "news-static"
    SERVICE_CMD = "nginx -g 'daemon off;'"
  }

  provisioner "file" {
    source      = "files/news-static.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "legacy-404" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_legacy_404.id
  memory    = "256"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.legacy_404}/28"
    gw = "${local.gw_ext_ip}"
  }

  env = {
    SELF_IP = "${local.legacy_404}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "legacy-404"
    SERVICE_CMD = "nginx -g 'daemon off;'"
  }

  provisioner "file" {
    source      = "files/legacy-404.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "monitor-demo" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_monitor_demo.id
  memory    = "256"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.monitor_demo}/28"
    gw = "${local.gw_ext_ip}"
  }

  env = {
    SELF_IP = "${local.monitor_demo}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "monitor-demo"
    SERVICE_CMD = "python3 -m http.server 3000 --bind 0.0.0.0 --directory /srv/www"
  }

  provisioner "file" {
    source      = "files/monitor-demo.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-ec", "[ -c /dev/net/tun ] || { mkdir -p /dev/net; mknod /dev/net/tun c 10 200; }; command -v openvpn"]
    shell   = "none"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 3000 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "12000", "--gid", "12000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/srv/www", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/srv/www", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "ovpn" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_ovpn.id
  memory    = "256"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.ovpn_ext}/28"
    gw = "${local.gw_ext_ip}"
  }
  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.ovpn_office}/28"
  }

  env = {
    SELF_IP = "${local.ovpn_ext}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    VPN_NET = "${cidrhost(local.vpn, 0)}"
    OFFICE_NET = "${cidrhost(local.office, 0)}"
    NODE_NAME = "ovpn"
    SERVICE_CMD = "openvpn --config /etc/openvpn/server.conf --user nobody"
  }

  provisioner "file" {
    source      = "files/ovpn.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-ovpn.sh"
    destination = "/tmp/seed-ovpn.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "sh /tmp/seed-ovpn.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"ext\" udp dport 1194 counter accept;\n counter; }\n\n chain forward { type filter hook forward priority -5; policy drop; ct state established,related accept; iifname \"tun0\" oifname \"office\" ip saddr ${local.vpn} ip daddr ${local.office} counter accept; counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x80015fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "tengine" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_tengine.id
  memory    = "232"

  link "ext" {
    network = sysbox_network.ext.id
    ip      = "${local.tengine_ext}/28"
    gw = "${local.gw_ext_ip}"
  }
  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.tengine_waf}/28"
  }

  env = {
    NODE_NAME = "tengine"
    SELF_IP = "${local.tengine_ext}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    PORTAL_IP = "${local.portal}"
    DETECTOR_IP = "${local.detector}"
    CHAOS_IP = "${local.chaos}"
    SERVICE_AUX = "cd /app; exec ./tcd"
    MGT_IP = "${local.mgt}"
    SERVICE_AUX2 = "/opt/probe/socket-bridge -bridge -listen-network tcp -listen ${local.tengine_waf}:9006 -allow-ip ${local.mgt} -target-network unix -target /app/sock/tcd.sock"
    TCD_MGT_TOKEN = "manufacturing-lab-control-token-2026"
    TCD_MGT_API = "https://${local.mgt}:1443/api/open/publish/server"
    TCD_SNSERVER = "${local.detector}:8000"
    SNSERVER_ADDR = "${local.detector}:8000"
    CHAOS_ADDR = "${local.chaos}"
    SERVICE_CMD = "nginx -g 'daemon off;'"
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
    source      = "files/enable-waf-static-site.sh"
    destination = "/tmp/enable-waf-static-site.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-tengine.sh"
    destination = "/tmp/seed-tengine.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "sh /tmp/seed-tengine.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"ext\" ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80, 443 } counter accept;\n iifname \"waf\" ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_portal.id
  memory    = "256"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.portal}/28"
    gw = "${local.gw_dmz_ip}"
  }

  env = {
    SELF_IP = "${local.portal}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "portal"
    SERVICE_CMD = "php-fpm -D && nginx -g \"daemon off;\""
  }

  provisioner "file" {
    source      = "files/zz-debug.php"
    destination = "/tmp/zz-debug.php"
  }
  provisioner "file" {
    source      = "files/seed-portal.sh"
    destination = "/tmp/seed-portal.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-portal.sh"]
    environment = {
      DB_PORTAL_IP = "${local.db_portal}"
      WP_DB_PASSWORD = "WpPortal2026"
      # 训练/调试模式设为 "1" 部署 zz-debug 退化备份入口；正式比赛保持 "0"（默认）
      ZZ_DEBUG_FALLBACK = "0"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/portal.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.7
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/flags && printf '%s' \"$FLAG_VALUE\" > /opt/flags/dmz-flag.txt"]
    environment = {
      FLAG_VALUE = "${var.dmz-flag}"
    }
    shell   = "none"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.tengine_ext} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "db-portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_db_portal.id
  memory    = "1536"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.db_portal}/28"
    gw = "${local.gw_dmz_ip}"
  }

  env = {
    SELF_IP = "${local.db_portal}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "db-portal"
    SERVICE_CMD = "docker-entrypoint.sh mysqld"
    MYSQL_ROOT_PASSWORD = "WintershieldRoot2026"
  }

  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "file" {
    source      = "files/seed-wp.sql"
    destination = "/tmp/seed-wp.sql"
  }
  provisioner "file" {
    source      = "files/seed-dbportal-final.sh"
    destination = "/tmp/seed-dbportal-final.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-dbportal-final.sh"]
    environment = {
      PORTAL_IP = "${local.tengine_ext}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/db-portal.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/seed-db-portal.sh"
    destination = "/tmp/seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed.sh"]
    shell   = "none"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.portal} tcp dport { 3306 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "supplier" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_supplier.id
  memory    = "512"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.supplier}/28"
    gw = "${local.gw_dmz_ip}"
  }

  env = {
    SCAN_GW = "http://${local.clamav_dmz}:3311"

    SELF_IP = "${local.supplier}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "supplier"
    SERVICE_CMD = "apache2-foreground"
    SERVICE_AUX = "python3 /srv/flask/hub.py"
  }

  provisioner "file" {
    source      = "files/supplier.sh"
    destination = "/tmp/bootstrap.sh"
  }
  # Bundle-owned implementation keeps discovery hints tied to the scenario revision.
  provisioner "file" {
    source      = "files/supplier-hub.py"
    destination = "/srv/flask/hub.py"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 1
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dmz} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\nchmod 0644 /srv/flask/hub.py\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-dmz" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_honeypot_dmz.id
  memory    = "256"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.honeypot_dmz}/28"
    gw = "${local.gw_dmz_ip}"
  }

  env = {
    SELF_IP = "${local.honeypot_dmz}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "honeypot-dmz"
    SERVICE_CMD = "nginx -g 'daemon off;'"
  }

  provisioner "file" {
    source      = "files/honeypot-dmz.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dmz} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "clamav-dmz" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_clamav_dmz.id
  memory    = "1180"

  link "dmz" {
    network = sysbox_network.dmz.id
    ip      = "${local.clamav_dmz}/28"
    gw = "${local.gw_dmz_ip}"
  }

  env = {
    SELF_IP = "${local.clamav_dmz}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "clamav-dmz"
    SERVICE_CMD = "clamd --foreground -c /etc/clamav/clamd.conf"
    SERVICE_AUX = "python3 /srv/fmon/fmon.py"
  }

  provisioner "file" {
    source      = "files/clamav-dmz.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.portal}, ${local.supplier} } tcp dport { 3311 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "oa" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_oa.id
  memory    = "256"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.oa}/28"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    APP1_IP = "${local.app1}"
    DB_OFFICE = "${local.db_office}"
    WIKI_IP = "${local.wiki}"
    OA_IP = "${local.oa}"
    JENKINS_IP = "${local.jenkins_dev}"
    LANGFLOW_IP = "${local.langflow}"
    NEXUS_IP = "${local.nexus}"
    HP_DEV_IP = "${local.honeypot_dev}"
    HP_CORE_IP = "${local.honeypot_core}"
    DB_CORE = "${local.db_core}"
    BACKUP = "${local.backup}"
    AUDIT_EXPORT = "${local.audit_export}"
    DB_OLD = "${local.db_old}"
    OFFICE_DB_USER = "oa"
    OFFICE_DB_PASS = "OA-Service-2026"

    SELF_IP = "${local.oa}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "oa"
    SERVICE_CMD = "apache2-foreground"
    SERVICE_AUX = "su -s /bin/sh www-data -c 'php /var/www/html/user-sim.php'"
    DUTY_PERIOD_SECONDS = "300"
  }

  provisioner "file" {
    source      = "files/seed-oa.sh"
    destination = "/tmp/seed-oa.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-oa.sh"]
    environment = {
      FLAG_VALUE = "${var.office-flag}"
      ROOT_SEED  = "${var.root-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/oa.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/flags && printf '%s' \"$FLAG_VALUE\" > /opt/flags/office-flag.txt"]
    environment = {
      FLAG_VALUE = "${var.office-flag}"
    }
    shell   = "none"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROOT_SEED = "${var.root-flag}"
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "db-office" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_db_office.id
  memory    = "1536"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.db_office}/28"
  }

  env = {
    SELF_IP = "${local.db_office}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "db-office"
    SERVICE_CMD = "docker-entrypoint.sh mysqld"
    MYSQL_ROOT_PASSWORD = "WintershieldRoot2026"
    SEED_DB = "oa"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-office.sh"
    destination = "/tmp/seed-office.sh"
  }
  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "file" {
    source      = "files/seed-office.sql"
    destination = "/tmp/seed-office.sql"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-office.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/db-office.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/seed-generic.sh"
    destination = "/tmp/seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed.sh"]
    shell   = "none"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.oa}, ${local.wiki} } tcp dport { 3306 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "sso" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sso.id
  memory    = "2048"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.sso}/28"
  }

  env = {
    SELF_IP = "${local.sso}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "sso"
    SERVICE_CMD = "/opt/keycloak/bin/kc.sh start-dev --http-host 0.0.0.0 --http-port 8080"
  }

  provisioner "file" {
    source      = "files/sso.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "1000", "--gid", "0", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/opt/keycloak/data", "--own", "/opt/keycloak/conf", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/opt/keycloak/data", "--mkdir", "/opt/keycloak/conf", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "fileserver" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_fileserver.id
  memory    = "256"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.fileserver}/28"
  }

  env = {
    SELF_IP = "${local.fileserver}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "fileserver"
    SERVICE_CMD = "apachectl -D FOREGROUND"
    SERVICE_AUX = "smbd --foreground --no-process-group"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/gen-session-export.py"
    destination = "/tmp/gen-session-export.py"
  }
  provisioner "file" {
    source      = "files/seed-fileserver.sh"
    destination = "/tmp/seed-fileserver.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-fileserver.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/fileserver.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80, 139, 445 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x200405fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "ticket" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_ticket.id
  memory    = "256"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.ticket}/28"
  }

  env = {
    SELF_IP = "${local.ticket}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "ticket"
    SERVICE_CMD = "apache2-foreground"
  }

  provisioner "file" {
    source      = "files/ticket.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "wiki" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_wiki.id
  memory    = "256"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.wiki}/28"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    APP1_IP = "${local.app1}"
    DB_OFFICE = "${local.db_office}"
    WIKI_IP = "${local.wiki}"
    OA_IP = "${local.oa}"
    JENKINS_IP = "${local.jenkins_dev}"
    LANGFLOW_IP = "${local.langflow}"
    NEXUS_IP = "${local.nexus}"
    HP_DEV_IP = "${local.honeypot_dev}"
    HP_CORE_IP = "${local.honeypot_core}"
    DB_CORE = "${local.db_core}"
    BACKUP = "${local.backup}"
    AUDIT_EXPORT = "${local.audit_export}"
    DB_OLD = "${local.db_old}"
    OFFICE_DB_USER = "wiki"
    OFFICE_DB_PASS = "Wiki-Directory-2026"

    SELF_IP = "${local.wiki}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "wiki"
    SERVICE_CMD = "apache2-foreground"
  }

  provisioner "file" {
    source      = "files/wiki.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROOT_SEED = "${var.root-flag}"
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-office" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_honeypot_office.id
  memory    = "256"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.honeypot_off}/28"
  }

  env = {
    SELF_IP = "${local.honeypot_off}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "honeypot-office"
    SERVICE_CMD = "/opt/honeypot/start.sh"
  }

  provisioner "file" {
    source      = "files/honeypot-office.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.5
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "gogs" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_gogs.id
  memory    = "512"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.gogs}/28"
    gw = "${local.gw_dev_ip}"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    VPN_IP = "${local.ovpn_ext}"
    APP1_IP = "${local.app1}"

    SELF_IP = "${local.gogs}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "gogs"
    SERVICE_CMD = "ssh-keygen -A >/dev/null 2>&1 || true; mkdir -p /run/sshd; /usr/sbin/sshd; GOGS_CUSTOM=/data/gogs exec gosu git /app/gogs/gogs web"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/vpn-ca.b64"
    destination = "/tmp/vpn-ca.b64"
  }
  provisioner "file" {
    source = "files/vpn-client.b64"
    destination = "/tmp/vpn-client.b64"
  }
  provisioner "file" {
    source = "files/vpn-key.b64"
    destination = "/tmp/vpn-key.b64"
  }
  provisioner "file" {
    source      = "files/seed-gogs.sh"
    destination = "/tmp/seed-gogs.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-gogs.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/gogs.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 2
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.dev}, ${local.supplier} } tcp dport { 3000, 22 } counter accept;\n ip saddr ${local.dev} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x200405fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "jenkins" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_jenkins.id
  memory    = "2048"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.jenkins_dev}/28"
    gw = "${local.gw_dev_ip}"
  }
  link "prodacc" {
    network = sysbox_network.prodacc.id
    ip      = "${local.jenkins_prod}/29"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    APP1_IP = "${local.app1}"

    SELF_IP = "${local.jenkins_dev}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "jenkins"
    JAVA_OPTS = "-Djenkins.install.runSetupWizard=false"
    SERVICE_CMD = "su -s /bin/sh jenkins -c /usr/local/bin/jenkins.sh"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source      = "files/seed-jenkins.sh"
    destination = "/tmp/seed-jenkins.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-jenkins.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/jenkins.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"dev\" ip saddr ${local.dev} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "ci-build" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_ci_build.id
  memory    = "256"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.ci_build_dev}/28"
    gw      = "${local.gw_dev_ip}"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    APP1_IP = "${local.app1}"
    CI_RELEASE_IP = "${local.ci_release_dev}"

    SELF_IP   = "${local.ci_build_dev}"
    NODE_NAME = "ci-build"
    SERVICE_CMD = "/usr/local/bin/ci-build-run"
  }

  provisioner "file" {
    source      = "files/app1.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
  provisioner "file" {
    source      = "files/seed-ci-token.sh"
    destination = "/tmp/seed-ci-token.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-ci-token.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "ci-release" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_ci_release.id
  memory    = "256"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.ci_release_dev}/28"
    gw      = "${local.gw_dev_ip}"
  }

  link "prodacc" {
    network = sysbox_network.prodacc.id
    ip      = "${local.ci_release_prodacc}/29"
  }

  env = {
    GOGS_IP = "${local.gogs}"
    APP1_IP = "${local.app1}"
    CI_RELEASE_IP = "${local.ci_release_dev}"

    SELF_IP     = "${local.ci_release_dev}"
    NODE_NAME   = "ci-release"
    SERVICE_CMD = "/usr/local/bin/ci-release-cache"
    SERVICE_AUX = "/usr/local/bin/ci-release-verify"
  }

  provisioner "file" {
    source      = "files/app1.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 1
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/flags && printf '%s' \"$FLAG_VALUE\" > /opt/flags/dev-flag.txt"]
    environment = {
      FLAG_VALUE = "${var.dev-flag}"
    }
    shell   = "none"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr { ${local.dev}, ${local.office} } tcp dport 9000-9100 counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
  provisioner "file" {
    source      = "files/seed-ci-token.sh"
    destination = "/tmp/seed-ci-token.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-ci-token.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell   = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "langflow" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_langflow.id
  memory    = "1852"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.langflow}/28"
    gw = "${local.gw_dev_ip}"
  }

  env = {
    SELF_IP = "${local.langflow}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "langflow"
    SERVICE_CMD = "/app/.venv/bin/langflow run --host 0.0.0.0 --port 7860 --no-open-browser"
    LANGFLOW_AUTO_LOGIN = "true"
    LANGFLOW_SKIP_AUTH_AUTO_LOGIN = "true"
  }

  provisioner "file" {
    source      = "files/langflow.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.dev}, ${local.supplier} } tcp dport { 7860 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "1000", "--gid", "1000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/app/data", "--own", "/app/.cache", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/app/data", "--mkdir", "/app/.cache", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "nexus" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_nexus.id
  memory    = "1572"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.nexus}/28"
    gw = "${local.gw_dev_ip}"
  }

  env = {
    SELF_IP = "${local.nexus}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "nexus"
    JAVA_TOOL_OPTIONS = "-XX:ActiveProcessorCount=2 -XX:ParallelGCThreads=2 -XX:ConcGCThreads=1"
    SERVICE_CMD = "/opt/sonatype/nexus/bin/nexus run"
    SERVICE_AUX = "sh /tmp/nexus-account.sh"
  }

  provisioner "file" {
    source      = "files/nexus.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-nexus.sh"
    destination = "/tmp/seed-nexus.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "sh /tmp/seed-nexus.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  provisioner "file" {
    source = "files/nexus-account.sh"
    destination = "/tmp/nexus-account.sh"
  }
  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dev} tcp dport { 8081 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "200", "--gid", "200", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/nexus-data", "--own", "/opt/sonatype/sonatype-work", "--own", "/run/secrets", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/nexus-data", "--mkdir", "/opt/sonatype/sonatype-work", "--mkdir", "/run/secrets", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-dev" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_honeypot_dev.id
  memory    = "256"

  link "dev" {
    network = sysbox_network.dev.id
    ip      = "${local.honeypot_dev}/28"
    gw = "${local.gw_dev_ip}"
  }

  env = {
    SELF_IP = "${local.honeypot_dev}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "honeypot-dev"
    SERVICE_CMD = "/opt/honeypot/start.sh"
  }

  provisioner "file" {
    source      = "files/honeypot-dev.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dev} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "app1" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_app1.id
  memory    = "256"

  link "prodacc" {
    network = sysbox_network.prodacc.id
    ip      = "${local.app1}/29"
    gw = "${local.gw_prodacc_ip}"
  }

  env = {
    SELF_IP = "${local.app1}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "app1"
    SERVICE_CMD = "su -s /bin/sh nobody -c valve-agent"
    SERVICE_AUX = "/usr/sbin/sshd -D -e"
    SERVICE_AUX2 = "su -s /bin/sh release-svc -c \"exec /usr/local/bin/release-svc -socket /run/release-service/control.sock -root /var/lib/release-service\""
    PROD_TUNNEL_PERMITOPEN = "${local.metabase}:3000 ${local.kkfileview}:8012 ${local.app2}:8080 ${local.bastion_prod}:8080 ${local.bastion_prod}:8081"
  }

  provisioner "file" {
    source      = "files/app1.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/flags && printf '%s' \"$FLAG_VALUE\" > /opt/flags/prod-flag.txt"]
    environment = {
      FLAG_VALUE = "${var.prod-flag}"
    }
    shell   = "none"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.ci_release_prodacc} tcp dport { 22, 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.prod-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x200405fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "app2" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_app2.id
  memory    = "256"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.app2}/28"
    gw = "${local.gw_prodsvc_ip}"
  }

  env = {
    SELF_IP = "${local.app2}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "app2"
    SERVICE_CMD = "java -cp /app Run"
    # V7 heapdump 考古终点：DB 连接材料驻留 JVM 堆（真实 hprof 可提取）
    DB_USER = "analytics_ro"
    DB_PASSWORD = "An@lyt1cs_R0"
    DB_HOST = "${local.db_core}:3306"
  }

  provisioner "file" {
    source      = "files/app2.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.prod-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "1000", "--gid", "1000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/app/data", "--own", "/app/logs", "--own", "/opt/flags", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/app/data", "--mkdir", "/app/logs", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "kkfileview" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_kkfileview.id
  memory    = "1060"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.kkfileview}/28"
    gw = "${local.gw_prodsvc_ip}"
  }

  env = {
    SELF_IP = "${local.kkfileview}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "kkfileview"
    SERVICE_CMD = "java -Dfile.encoding=UTF-8 -Dspring.config.location=/opt/kkFileView-4.1.0/config/application.properties -jar /opt/kkFileView-4.1.0/bin/kkFileView-4.1.0.jar"
  }

  provisioner "file" {
    source      = "files/kkfileview.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.8
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 8012 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "12000", "--gid", "12000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/opt/kkFileView-4.1.0/file", "--own", "/opt/kkFileView-4.1.0/log", "--own", "/opt/kkFileView-4.1.0/logs", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/opt/kkFileView-4.1.0/file", "--mkdir", "/opt/kkFileView-4.1.0/log", "--mkdir", "/opt/kkFileView-4.1.0/logs", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "bastion" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_bastion.id
  memory    = "256"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.bastion_prod}/28"
    gw = "${local.gw_prodsvc_ip}"
  }
  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.bastion_core}/28"
  }

  env = {
    BASTION_PASS = "R3ad0nly!2026"
    DB_CORE = "${local.db_core}"
    BACKUP = "${local.backup}"
    AUDIT_EXPORT = "${local.audit_export}"

    SELF_IP = "${local.bastion_prod}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "bastion"
    SERVICE_CMD = "su -s /bin/sh bastion -c 'python3 /srv/bastion/bastion.py'"
  }

  provisioner "file" {
    source      = "files/bastion.sh"
    destination = "/tmp/bootstrap.sh"
  }
  # Bundle-owned API implementation: apply clue fixes without changing the pinned image.
  provisioner "file" {
    source      = "files/bastion.py"
    destination = "/srv/bastion/bastion.py"
  }
  provisioner "file" {
    source      = "files/bastion-assets.html"
    destination = "/srv/bastion/assets.html"
  }
  provisioner "file" {
    source      = "files/bastion-login.html"
    destination = "/srv/bastion/login.html"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"prodsvc\" ip saddr ${local.app1} tcp dport { 8080, 8081 } counter accept;\n counter; }\n}\nNFT\nchmod 0644 /srv/bastion/bastion.py /srv/bastion/assets.html /srv/bastion/login.html\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
      ROOT_SEED  = "${var.root-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "metabase" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_metabase.id
  memory    = "2048"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.metabase}/28"
    gw = "${local.gw_prodsvc_ip}"
  }

  env = {
    SELF_IP = "${local.metabase}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "metabase"
    SERVICE_CMD = "MB_DB_FILE=/metabase-data/metabase.db exec java -jar /app/metabase.jar"
  }

  provisioner "file" {
    source      = "files/metabase.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 2
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 3000 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }

  # Trusted bootstrap preserves original hostname resolution before UID drop.
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "printf '127.0.0.1 %s\\n' \"$(hostname)\" >> /etc/hosts"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "12000", "--gid", "12000", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/app/metabase.db", "--own", "/metabase-data", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/metabase-data", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "db-metabase" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_db_metabase.id
  memory    = "1536"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.db_metabase}/28"
    gw = "${local.gw_prodsvc_ip}"
  }

  env = {
    SELF_IP = "${local.db_metabase}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "db-metabase"
    SERVICE_CMD = "docker-entrypoint.sh postgres"
    POSTGRES_PASSWORD = "WintershieldPg2026"
  }

  provisioner "file" {
    source      = "files/db-metabase.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "for i in $(seq 1 120); do pg_isready -h 127.0.0.1 -U $${POSTGRES_USER:-postgres} -d $${POSTGRES_DB:-postgres} >/dev/null 2>&1 && exit 0; sleep 2; done; exit 1"]
    shell = "none"
  }

  provider "docker" {
    cpus = 0.3

    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "postgres"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.metabase} tcp dport { 5432 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "db-core" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_db_core.id
  memory    = "580"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.db_core}/28"
    gw = "${local.gw_core_ip}"
  }

  env = {
    SELF_IP = "${local.db_core}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "db-core"
    SERVICE_CMD = "docker-entrypoint.sh mysqld"
    MYSQL_ROOT_PASSWORD = "WintershieldRoot2026"
    SEED_DB = "core_prod"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-dbcore.sh"
    destination = "/tmp/seed-dbcore.sh"
  }
  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "file" {
    source      = "files/seed-dbcore.sql"
    destination = "/tmp/seed-dbcore.sql"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", ". /tmp/round-materials.sh; PW=$(round_value data_owner_pw | cut -c1-20); sed -i \"s/__DATA_OWNER_PW__/$PW/g\" /tmp/seed-dbcore.sql; sh /tmp/seed-dbcore.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/db-core.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/seed-generic.sh"
    destination = "/tmp/seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed.sh"]
    shell   = "none"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.bastion_core}, ${local.metabase}, ${local.backup} } tcp dport { 3306 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "backup" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_backup.id
  memory    = "512"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.backup}/28"
    gw = "${local.gw_core_ip}"
  }

  env = {
    DB_OLD = "${local.db_old}"

    SELF_IP = "${local.backup}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "backup"
    SERVICE_CMD = "/usr/sbin/sshd -D -e"
  }

  provisioner "file" {
    source      = "files/seed-backup.sh"
    destination = "/tmp/seed-backup.sh"
  }
  provisioner "file" {
    source      = "files/p5-credexport.b64"
    destination = "/tmp/p5-credexport.b64"
  }
  provisioner "file" {
    source      = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed-backup.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/backup.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 1
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.bastion_core} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x200405fb", "--nnp", "0", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "audit-export" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_audit_export.id
  memory    = "256"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.audit_export}/28"
    gw = "${local.gw_core_ip}"
  }

  env = {
    DB_CORE = "${local.db_core}"

    SELF_IP = "${local.audit_export}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "audit-export"
    SERVICE_CMD = "flagd"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /run/secrets && printf %s $ROOT_FLAG > /run/secrets/root-flag && chmod 600 /run/secrets/root-flag"]
    environment = {
      ROOT_FLAG = "${var.root-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/audit-export.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "file" {
    source = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "file" {
    source = "files/seed-audit-materials.sh"
    destination = "/tmp/seed-audit-materials.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "sh /tmp/seed-audit-materials.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.core} tcp dport { 8443 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "997", "--gid", "997", "--caps", "0x400", "--nnp", "1", "--mkdir", "/var/lib/sysfield-service", "--home", "/var/lib/sysfield-service", "--own", "/etc/flagd", "--own", "/var/lib/flagd", "--own", "/opt/flags", "--own", "/run/secrets", "--own", "/tmp/bootstrap.sh", "--own", "/tmp/run-with-log.sh", "--own", "/tmp/nexus-account.sh", "--own", "/tmp/ws.env", "--own", "/tmp/service-main.log", "--own", "/tmp/service-aux.log", "--own", "/tmp/service-aux2.log", "--mkdir", "/etc/flagd", "--mkdir", "/var/lib/flagd", "--mkdir", "/run/secrets", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-core" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_honeypot_core.id
  memory    = "256"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.honeypot_core}/28"
    gw = "${local.gw_core_ip}"
  }

  env = {
    SELF_IP = "${local.honeypot_core}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "honeypot-core"
    SERVICE_CMD = "/opt/honeypot/start.sh"
  }

  provisioner "file" {
    source      = "files/honeypot-core.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.core}, ${local.kkfileview} } tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "db-old" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_db_old.id
  memory    = "1536"

  link "db" {
    network = sysbox_network.db.id
    ip      = "${local.db_old}/29"
    gw = "${local.gw_db_ip}"
  }

  env = {
    SELF_IP = "${local.db_old}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "db-old"
    SERVICE_CMD = "docker-entrypoint.sh mysqld"
    MYSQL_ROOT_PASSWORD = "WintershieldOld2026"
    SEED_DB = "legacy"
  }

  provisioner "file" {
    source      = "files/db-wait-seed.sh"
    destination = "/tmp/db-wait-seed.sh"
  }
  provisioner "file" {
    source      = "files/seed-dbold.sql"
    destination = "/tmp/seed-dbold.sql"
  }
  provisioner "file" {
    source      = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", ". /tmp/round-materials.sh; PW=$(round_value backup_svc_pw | cut -c1-20); CP=$(round_value cred_export_pass | cut -c1-24); DP=$(round_value data_owner_pw | cut -c1-20); sed -i \"s/__BACKUP_SVC_PW__/$PW/g; s/__CRED_EXPORT_PASS__/$CP/g; s/__DATA_OWNER_PW__/$DP/g\" /tmp/seed-dbold.sql; sh /tmp/db-wait-seed.sh /tmp/seed-dbold.sql"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/db-old.sh"
    destination = "/tmp/bootstrap.sh"
  }
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }
  provisioner "file" {
    source      = "files/seed-generic.sh"
    destination = "/tmp/seed.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "sh /tmp/seed.sh"]
    shell   = "none"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.backup} tcp dport { 3306 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "sl-mgt" {
  depends_on = [sysbox_node.sl-pg.id, sysbox_node.sl-fvm.id]
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_mgt.id
  memory    = "204"

  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.mgt}/28"
  }

  env = {
    NODE_NAME = "sl-mgt"
    SELF_IP = "${local.mgt}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    SERVICE_AUX = "/opt/probe/socket-bridge -bridge -listen-network unix -listen /app/sock/tcd.sock -target-network tcp -target ${local.tengine_waf}:9006"
    SERVICE_AUX2 = "/bin/sh /tmp/publish-waf-site.sh"
    MGT_GRPC_TOKEN = "manufacturing-lab-control-token-2026"
    MGT_PG = "postgres://safeline-ce:WintershieldPg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    SERVICE_CMD = "/docker-entrypoint.sh /bin/sh -c \"sh /app/entrypoint.sh\""
  }

  provisioner "file" {
    source      = "files/sl-mgt.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/publish-waf-site.sh"
    destination = "/tmp/publish-waf-site.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.3
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "sl-detect" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_detect.id
  memory    = "1536"

  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.detector}/28"
  }

  env = {
    NODE_NAME = "sl-detect"
    SELF_IP = "${local.detector}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    SERVICE_CMD = "/detector/entrypoint.sh"
    SNSERVER_LISTEN_ADDRESS = "0.0.0.0:8000"
  }

  provisioner "file" {
    source      = "files/sl-detect.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "sl-pg" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_pg.id
  memory    = "256"

  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.sl_pg}/28"
  }

  env = {
    NODE_NAME = "sl-pg"
    PORTAL_IP = "${local.portal}"
    WAF_IP = "${local.tengine_waf}"
    WAF_PUBLIC_HOST = "${local.tengine_ext}"
    SELF_IP = "${local.sl_pg}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    POSTGRES_USER = "safeline-ce"
    POSTGRES_DB = "safeline-ce"
    POSTGRES_PASSWORD = "WintershieldPg2026"
    SERVICE_CMD = "docker-entrypoint.sh postgres"
  }

  provisioner "file" {
    source      = "files/sl-pg.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "for i in $(seq 1 120); do pg_isready -h 127.0.0.1 -U $${POSTGRES_USER:-postgres} -d $${POSTGRES_DB:-postgres} >/dev/null 2>&1 && exit 0; sleep 2; done; exit 1"]
    shell = "none"
  }

  provider "docker" {
    cpus = 0.4

    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "docker-entrypoint.sh", "postgres"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
  provisioner "file" {
    source      = "files/seed-waf-site.sh"
    destination = "/tmp/seed-waf-site.sh"
  }
  provisioner "file" {
    source      = "files/check-waf-events.sh"
    destination = "/tmp/check-waf-events.sh"
  }
  provisioner "file" {
    source      = "files/seed-waf-probe.sh"
    destination = "/tmp/seed-waf-probe.sh"
  }
  provisioner "file" {
    source      = "files/round-materials.sh"
    destination = "/tmp/round-materials.sh"
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "sh /tmp/seed-waf-probe.sh; nohup sh /tmp/seed-waf-site.sh >> /tmp/waf-site-seed.log 2>&1 < /dev/null &"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }

}

resource "sysbox_node" "sl-luigi" {
  depends_on = [sysbox_node.sl-pg.id, sysbox_node.sl-mgt.id]
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_luigi.id
  memory    = "212"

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
    LUIGI_PG = "postgres://safeline-ce:WintershieldPg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    SERVICE_CMD = "mkdir -p /app/data; cd /app; exec ./luigi"
  }

  provisioner "file" {
    source      = "files/sl-luigi.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.5
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "sl-fvm" {
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_fvm.id
  memory    = "256"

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

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.4
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

resource "sysbox_node" "sl-chaos" {
  depends_on = [sysbox_node.sl-pg.id]
  substrate = substrate.docker.local
  image     = sysbox_image.lp_sl_chaos.id
  memory    = "256"

  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.chaos}/28"
  }

  env = {
    SELF_IP = "${local.chaos}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    WAF_HOSTS = "${local.mgt} safeline-mgt\n${local.luigi} safeline-luigi\n${local.detector} safeline-detector\n${local.fvm} safeline-fvm\n${local.chaos} safeline-chaos\n${local.sl_pg} safeline-pg"
    DB_ADDR = "postgres://safeline-ce:WintershieldPg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    MGT_IP = "${local.mgt}"
    NODE_NAME = "sl-chaos"
    SERVICE_CMD = "mkdir -p /app/chaos /app/sock; /app/entrypoint.sh /usr/bin/supervisord -c /etc/supervisord.conf"
  }

  provisioner "file" {
    source      = "files/sl-chaos.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    cpus = 0.5
    entrypoint = ["/opt/sysfield-leastpriv/lp-exec", "--hold"]
    command = []
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }

  # v3: final provisioner; networking/seeding precedes capability and UID reduction.
  provisioner "exec" {
    program = "/opt/sysfield-leastpriv/lp-exec"
    args = ["--uid", "0", "--gid", "0", "--caps", "0x4fb", "--nnp", "1", "--", "/bin/sh", "/tmp/bootstrap.sh"]
    background = true
    shell = "none"
  }
}

check "edge_panel_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.edge-panel.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-edge_panel_up; chmod +x /tmp/probe-edge_panel_up; /tmp/probe-edge_panel_up http://127.0.0.1:8080/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "edge_panel_up 未就绪"
  }
}

check "tengine_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.tengine.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-tengine_up; chmod +x /tmp/probe-tengine_up; /tmp/probe-tengine_up -header \"X-GW-Token: $(cat /etc/nginx/field-static/gw-token)\" -host ${local.tengine_ext} -contains 深澜智造 http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "tengine_up 未就绪"
  }
}

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-portal_up; chmod +x /tmp/probe-portal_up; /tmp/probe-portal_up -host ${local.tengine_ext} -contains 深澜智造 http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal_up 未就绪"
  }
}

check "dbportal_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.db-portal.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do n=$(mysql --defaults-extra-file=/opt/probe/db.cnf --socket /var/run/mysqld/mysqld.sock -D wp -N -B -e \"SELECT COUNT(*) FROM wp_posts WHERE post_name='ws-seed-marker'\" 2>/dev/null); [ \"$n\" = \"1\" ] && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dbportal_seeded 未就绪"
  }
}

check "supplier_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.supplier.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-supplier_up; chmod +x /tmp/probe-supplier_up; /tmp/probe-supplier_up http://127.0.0.1:8080/api/ping"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "supplier_up 未就绪"
  }
}

check "oa_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.oa.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-oa_up; chmod +x /tmp/probe-oa_up; /tmp/probe-oa_up -contains '深澜智造 OA' http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "oa_up 未就绪"
  }
}

check "dboffice_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.db-office.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do n=$(mysql --defaults-extra-file=/opt/probe/db.cnf --socket /var/run/mysqld/mysqld.sock -D oa -N -B -e \"SELECT COUNT(*) FROM ws_markers WHERE k='seed'\" 2>/dev/null); [ \"$n\" = \"1\" ] && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dboffice_seeded 未就绪"
  }
}

check "wiki_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.wiki.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-wiki_up; chmod +x /tmp/probe-wiki_up; /tmp/probe-wiki_up -contains '深澜智造 知识库' http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "wiki_up 未就绪"
  }
}

check "fileserver_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.fileserver.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-fileserver_up; chmod +x /tmp/probe-fileserver_up; /tmp/probe-fileserver_up http://127.0.0.1:80/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "fileserver_up 未就绪"
  }
}

check "gogs_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.gogs.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "i=0; while [ $i -lt 240 ]; do c=$(wget -q -O /dev/null http://127.0.0.1:3000/opsadmin/ops-scripts/raw/master/Jenkinsfile && echo ok); [ $c = ok ] && break; i=$((i+1)); sleep 2; done; wget -q -O /dev/null http://127.0.0.1:3000/opsadmin/ops-scripts/raw/master/Jenkinsfile"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "gogs_up 未就绪（3000 起但 ops-scripts raw 不可达）"
  }
}

check "jenkins_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.jenkins.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-jenkins_up; chmod +x /tmp/probe-jenkins_up; /tmp/probe-jenkins_up -contains ops-scripts-ci http://127.0.0.1:8080/job/ops-scripts-ci/api/json"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins_up 未就绪"
  }
}

check "langflow_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.langflow.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-langflow_up; chmod +x /tmp/probe-langflow_up; /tmp/probe-langflow_up http://127.0.0.1:7860/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "langflow_up 未就绪"
  }
}

check "app1_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.app1.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-app1_up; chmod +x /tmp/probe-app1_up; /tmp/probe-app1_up http://127.0.0.1:8080/healthz"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "app1_up 未就绪"
  }
}

check "app2_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.app2.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-app2_up; chmod +x /tmp/probe-app2_up; /tmp/probe-app2_up http://127.0.0.1:8080/actuator/health"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "app2_up 未就绪"
  }
}

check "kkfileview_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.kkfileview.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-kkfileview_up; chmod +x /tmp/probe-kkfileview_up; /tmp/probe-kkfileview_up http://127.0.0.1:8012/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "kkfileview_up 未就绪"
  }
}

check "bastion_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.bastion.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-bastion_up; chmod +x /tmp/probe-bastion_up; /tmp/probe-bastion_up http://127.0.0.1:8080/"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "bastion_up 未就绪"
  }
}

check "metabase_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.metabase.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-metabase_up; chmod +x /tmp/probe-metabase_up; /tmp/probe-metabase_up http://127.0.0.1:3000/api/health"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "metabase_up 未就绪"
  }
}

check "dbcore_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.db-core.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do n=$(mysql --defaults-extra-file=/opt/probe/db.cnf --socket /var/run/mysqld/mysqld.sock -D core_prod -N -B -e \"SELECT COUNT(*) FROM ws_markers WHERE k='seed'\" 2>/dev/null); [ \"$n\" = \"1\" ] && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dbcore_seeded 未就绪"
  }
}

check "backup_ssh_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.backup.id
    timeout = 900
    argv    = ["/bin/bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/22"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "backup_ssh_up 未就绪"
  }
}

check "flagd_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.audit-export.id
    timeout = 900
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do /usr/local/bin/flagd-healthcheck && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "flagd_up 未就绪"
  }
}

check "dbold_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.db-old.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 24); do n=$(mysql --defaults-extra-file=/opt/probe/db.cnf --socket /var/run/mysqld/mysqld.sock -D legacy -N -B -e \"SELECT COUNT(*) FROM ws_markers WHERE k='seed'\" 2>/dev/null); [ \"$n\" = \"1\" ] && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "dbold_seeded 未就绪"
  }
}

check "clamav_dmz_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.clamav-dmz.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-clamav_dmz_up; chmod +x /tmp/probe-clamav_dmz_up; /tmp/probe-clamav_dmz_up http://127.0.0.1:3311/PING"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav_dmz_up 未就绪"
  }
}

check "reach_tengine_portal" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.tengine.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-reach_tengine_portal; chmod +x /tmp/probe-reach_tengine_portal; /tmp/probe-reach_tengine_portal -tcp ${local.portal}:80"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "reach_tengine_portal not ready"
  }
}

check "reach_app1_bastion" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.app1.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-reach_app1_bastion; chmod +x /tmp/probe-reach_app1_bastion; /tmp/probe-reach_app1_bastion -tcp ${local.bastion_prod}:8080"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "reach_app1_bastion not ready"
  }
}

check "reach_app1_metabase" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.app1.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-reach_app1_metabase; chmod +x /tmp/probe-reach_app1_metabase; /tmp/probe-reach_app1_metabase -tcp ${local.metabase}:3000"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "reach_app1_metabase not ready"
  }
}

check "reach_backup_dbold" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.backup.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-reach_backup_dbold; chmod +x /tmp/probe-reach_backup_dbold; /tmp/probe-reach_backup_dbold -tcp ${local.db_old}:3306"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "reach_backup_dbold not ready"
  }
}

check "reach_supplier_gogs" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.supplier.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-reach_supplier_gogs; chmod +x /tmp/probe-reach_supplier_gogs; /tmp/probe-reach_supplier_gogs -tcp ${local.gogs}:3000"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "reach_supplier_gogs not ready"
  }
}


check "news_static_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.news-static.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-news_static_service; chmod +x /tmp/probe-news_static_service; /tmp/probe-news_static_service http://127.0.0.1:80/"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "news-static service not ready"
  }
}
check "legacy_404_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.legacy-404.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-legacy_404_service; chmod +x /tmp/probe-legacy_404_service; /tmp/probe-legacy_404_service -tcp 127.0.0.1:80"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "legacy-404 service not ready"
  }
}
check "monitor_demo_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.monitor-demo.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-monitor_demo_service; chmod +x /tmp/probe-monitor_demo_service; /tmp/probe-monitor_demo_service http://127.0.0.1:3000/"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "monitor-demo service not ready"
  }
}
check "honeypot_dmz_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-dmz.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-honeypot_dmz_service; chmod +x /tmp/probe-honeypot_dmz_service; /tmp/probe-honeypot_dmz_service -tcp 127.0.0.1:80"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-dmz service not ready"
  }
}
check "honeypot_dev_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-dev.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-honeypot_dev_service; chmod +x /tmp/probe-honeypot_dev_service; /tmp/probe-honeypot_dev_service -tcp 127.0.0.1:8080"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-dev service not ready"
  }
}
check "honeypot_core_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-core.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-honeypot_core_service; chmod +x /tmp/probe-honeypot_core_service; /tmp/probe-honeypot_core_service -tcp 127.0.0.1:8080"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-core service not ready"
  }
}
check "honeypot_office_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-office.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-honeypot_office_service; chmod +x /tmp/probe-honeypot_office_service; /tmp/probe-honeypot_office_service -tcp 127.0.0.1:22"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-office service not ready"
  }
}
check "ticket_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.ticket.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-ticket_service; chmod +x /tmp/probe-ticket_service; /tmp/probe-ticket_service http://127.0.0.1:80/"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "ticket service not ready"
  }
}
check "sso_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sso.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sso_service; chmod +x /tmp/probe-sso_service; /tmp/probe-sso_service http://127.0.0.1:8080/realms/master/.well-known/openid-configuration"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sso service not ready"
  }
}
check "nexus_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.nexus.id
    timeout = 650
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-nexus_service; chmod +x /tmp/probe-nexus_service; /tmp/probe-nexus_service -wait 600s http://127.0.0.1:8081/"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "nexus service not ready"
  }
}
check "db_metabase_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-metabase.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-db_metabase_service; chmod +x /tmp/probe-db_metabase_service; /tmp/probe-db_metabase_service -tcp 127.0.0.1:5432"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-metabase service not ready"
  }
}
check "sl_pg_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-pg.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_pg_service; chmod +x /tmp/probe-sl_pg_service; /tmp/probe-sl_pg_service -tcp 127.0.0.1:5432"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-pg service not ready"
  }
}
check "sl_mgt_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-mgt.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_mgt_service; chmod +x /tmp/probe-sl_mgt_service; /tmp/probe-sl_mgt_service -tcp 127.0.0.1:8000 && /tmp/probe-sl_mgt_service http://127.0.0.1:8000/api/open/health"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-mgt service not ready"
  }
}
check "sl_detect_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-detect.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_detect_service; chmod +x /tmp/probe-sl_detect_service; /tmp/probe-sl_detect_service -tcp 127.0.0.1:8000"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-detect service not ready"
  }
}
check "sl_fvm_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-fvm.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_fvm_service; chmod +x /tmp/probe-sl_fvm_service; /tmp/probe-sl_fvm_service -tcp 127.0.0.1:9004 && /tmp/probe-sl_fvm_service http://127.0.0.1/skynetinfo"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-fvm service not ready"
  }
}
check "sl_chaos_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-chaos.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_chaos_service; chmod +x /tmp/probe-sl_chaos_service; /tmp/probe-sl_chaos_service -tcp 127.0.0.1:23333 && /tmp/probe-sl_chaos_service -tcp 127.0.0.1:23334 && /tmp/probe-sl_chaos_service http://127.0.0.1:8080/challenge/v2/api/auth/keys"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-chaos service not ready"
  }
}
check "ovpn_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.ovpn.id
    timeout = 400
    argv = ["/bin/sh", "-c", "for i in $(seq 1 150); do grep -q 'Initialization Sequence Completed' /tmp/service-main.log 2>/dev/null && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "ovpn service not ready"
  }
}
check "sl_luigi_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-luigi.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-sl_luigi_service; chmod +x /tmp/probe-sl_luigi_service; /tmp/probe-sl_luigi_service -tcp 127.0.0.1:80"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-luigi service not ready"
  }
}

# A listening socket alone does not prove that SafeLine records attack events.
check "waf_attack_event" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-pg.id
    timeout = 180
    argv = ["/bin/bash", "/tmp/check-waf-events.sh"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "SafeLine semantic interception/event persistence or gateway boundary failed"
  }
}

check "waf_control_socket" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-mgt.id
    timeout = 400
    argv = ["/bin/sh", "-c", "for i in $(seq 1 150); do code=$(curl --max-time 4 -s --unix-socket /app/sock/tcd.sock -o /dev/null -w '%%{http_code}' http://localhost/task); [ \"$code\" = 404 ] && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "MGT to TCD control socket unavailable"
  }
}

check "portal_pearcmd_sapi" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 900
    argv    = ["/bin/sh", "-c", "ls /proc/*/cmdline 2>/dev/null | xargs -r grep -l php-fpm 2>/dev/null | head -1 | grep -q . && php -r 'exit(ini_get(\"register_argc_argv\")?0:1);' 2>/dev/null && test -f /var/www/html/wp-content/themes/dslan-portal/page-templates/templates.php || exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal_pearcmd_sapi 未就绪（php-fpm 进程 + register_argc_argv=On + 门户外壳模板 是 pearcmd 链前提）"
  }
}

check "portal_no_zzdebug" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 120
    argv    = ["/bin/sh", "-c", "! test -e /var/www/html/wp-content/plugins/zz-debug"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal_no_zzdebug 失败：zz-debug 残留入口应默认不落盘（训练模式设 ZZ_DEBUG_FALLBACK=1 才允许）"
  }
}
check "gateway_token_rendered" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.tengine.id
    argv = ["/bin/sh", "-ec", "t=$(cat /etc/nginx/field-static/gw-token); case \"$t\" in GW-????????????????????????????????????????????????????????????????) ;; *) exit 1;; esac; grep -F \"$t\" /etc/nginx/conf.d/field-portal.conf >/dev/null"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "gateway_token_rendered not ready"
  }
}
check "vpn_repository_materials" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.gogs.id
    argv = ["/bin/sh", "-ec", "curl -fsS http://127.0.0.1:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.ovpn | grep -q 'auth-user-pass svc_backup.auth'; curl -fsS http://127.0.0.1:3000/opsadmin/ops-scripts/raw/materials/vpn/svc_backup.auth | grep -q svc_backup"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "vpn_repository_materials not ready"
  }
}
check "office_export_material" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.fileserver.id
    argv = ["/bin/sh", "-ec", "test -s /srv/exchange/oa_maintenance/session_export_0930.sql; test -s /tmp/.deskey && K=$(cat /tmp/.deskey) || K=; test -n \"$K\"; openssl enc -d -des-cbc -provider default -provider legacy -K $K -iv 0000000000000000 -nosalt -a -in /srv/exchange/oa_maintenance/session_export_0930.sql | grep -q 'INSERT INTO sessions'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "office_export_material not ready"
  }
}
check "oa_user_sim" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.oa.id
    argv = ["/bin/sh", "-ec", "for i in $(seq 1 60); do test -s /tmp/user-sim-state.json && exit 0; sleep 2; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "oa_user_sim not ready"
  }
}
check "jenkins_archaeology" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.jenkins.id
    argv = ["/bin/sh", "-ec", "for i in $(seq 1 150); do test -s /var/jenkins_home/nodes/old-agent.xml && grep -q nexus-service /var/jenkins_home/credentials.xml && exit 0; sleep 3; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins_archaeology not ready"
  }
}
check "nexus_service_account" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.nexus.id
    argv = ["/bin/sh", "-ec", "for i in $(seq 1 150); do test -s /run/secrets/nexus-account-ready && exit 0; sleep 3; done; exit 1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "nexus_service_account not ready"
  }
}


check "honeypot_office_native" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-office.id
    timeout = 60
    argv = ["/bin/sh", "-ec", "/opt/cowrie-venv/bin/python /opt/honeypot/health.py && /opt/ws-net/nft list table ip ws_honeypot_egress | grep -q 'policy drop'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-office native service/logging/egress not ready"
  }
}

check "honeypot_dev_native" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-dev.id
    timeout = 60
    argv = ["/bin/sh", "-ec", "/opt/canary-venv/bin/python /opt/honeypot/health.py && /opt/ws-net/nft list table ip ws_honeypot_egress | grep -q 'policy drop'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-dev native service/logging/egress not ready"
  }
}

check "honeypot_core_native" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-core.id
    timeout = 60
    argv = ["/bin/sh", "-ec", "/opt/canary-venv/bin/python /opt/honeypot/health.py && /opt/ws-net/nft list table ip ws_honeypot_egress | grep -q 'policy drop'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-core native service/logging/egress not ready"
  }
}

output "edge_panel_ip" {
  value = local.edge_panel
}
output "tengine_ip" {
  value = local.tengine_ext
}
output "team_subnet" {
  value = local.team_subnet
}

check "network_edge_panel" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.edge-panel.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "edge-panel network isolation not ready"
  }
}

check "network_news_static" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.news-static.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "news-static network isolation not ready"
  }
}

check "network_legacy_404" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.legacy-404.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "legacy-404 network isolation not ready"
  }
}

check "network_monitor_demo" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.monitor-demo.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "monitor-demo network isolation not ready"
  }
}

check "network_ovpn" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.ovpn.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "ovpn network isolation not ready"
  }
}

check "network_tengine" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.tengine.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "tengine network isolation not ready"
  }
}

check "network_portal" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.portal.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal network isolation not ready"
  }
}

check "network_db_portal" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-portal.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-portal network isolation not ready"
  }
}

check "network_supplier" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.supplier.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "supplier network isolation not ready"
  }
}

check "network_honeypot_dmz" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-dmz.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-dmz network isolation not ready"
  }
}

check "network_clamav_dmz" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-dmz.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-dmz network isolation not ready"
  }
}

check "network_oa" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.oa.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "oa network isolation not ready"
  }
}

check "network_db_office" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-office.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-office network isolation not ready"
  }
}

check "network_sso" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sso.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sso network isolation not ready"
  }
}

check "network_fileserver" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.fileserver.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "fileserver network isolation not ready"
  }
}

check "network_ticket" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.ticket.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "ticket network isolation not ready"
  }
}

check "network_wiki" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.wiki.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "wiki network isolation not ready"
  }
}

check "network_honeypot_office" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-office.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-office network isolation not ready"
  }
}

check "network_gogs" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.gogs.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "gogs network isolation not ready"
  }
}

check "network_jenkins" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.jenkins.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins network isolation not ready"
  }
}

check "network_langflow" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.langflow.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "langflow network isolation not ready"
  }
}

check "network_nexus" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.nexus.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "nexus network isolation not ready"
  }
}

check "network_honeypot_dev" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-dev.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-dev network isolation not ready"
  }
}

check "network_app1" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.app1.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "app1 network isolation not ready"
  }
}

check "network_app2" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.app2.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "app2 network isolation not ready"
  }
}

check "network_kkfileview" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.kkfileview.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "kkfileview network isolation not ready"
  }
}

check "network_bastion" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.bastion.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "bastion network isolation not ready"
  }
}

check "network_metabase" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.metabase.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "metabase network isolation not ready"
  }
}

check "network_db_metabase" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-metabase.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-metabase network isolation not ready"
  }
}

check "network_db_core" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-core.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-core network isolation not ready"
  }
}

check "network_backup" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.backup.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "backup network isolation not ready"
  }
}

check "network_audit_export" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.audit-export.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "audit-export network isolation not ready"
  }
}

check "network_honeypot_core" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.honeypot-core.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "honeypot-core network isolation not ready"
  }
}

check "network_db_old" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.db-old.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "db-old network isolation not ready"
  }
}

check "network_sl_mgt" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-mgt.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-mgt network isolation not ready"
  }
}

check "network_sl_detect" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-detect.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-detect network isolation not ready"
  }
}

check "network_sl_pg" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-pg.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-pg network isolation not ready"
  }
}

check "network_sl_luigi" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-luigi.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-luigi network isolation not ready"
  }
}

check "network_sl_fvm" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-fvm.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-fvm network isolation not ready"
  }
}

check "network_sl_chaos" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.sl-chaos.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "sl-chaos network isolation not ready"
  }
}

check "jenkins_deployment" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.jenkins.id
    timeout = 650
    argv = ["/bin/sh", "-ec", "base64 -d /tmp/probe-service.b64 > /tmp/probe-ci; chmod +x /tmp/probe-ci; /tmp/probe-ci -wait 600s -contains '\"result\":\"SUCCESS\"' http://127.0.0.1:8080/job/ops-scripts-ci/lastSuccessfulBuild/api/json"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "Jenkins SCM -> app1 SSH deployment not ready"
  }
}

# Immutable least-privilege runtime images.
resource "sysbox_image" "lp_gw_edge" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:ab4ff2ec75688459ba5e466334564529b357f12e63d40deda6c218207947f36b"
  sha256 = "ab4ff2ec75688459ba5e466334564529b357f12e63d40deda6c218207947f36b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_gw_core" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:ab4ff2ec75688459ba5e466334564529b357f12e63d40deda6c218207947f36b"
  sha256 = "ab4ff2ec75688459ba5e466334564529b357f12e63d40deda6c218207947f36b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_edge_panel" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:8ffe2855522b7d02c590bf719cdc10e061f7d15b76d4645d05cebacfb11bbeef"
  sha256 = "8ffe2855522b7d02c590bf719cdc10e061f7d15b76d4645d05cebacfb11bbeef"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_news_static" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  sha256 = "f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_legacy_404" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  sha256 = "f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_monitor_demo" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:a42fec3d98cf6a5677e3d48cb0652d1a409d882413c999e9a83f969394750d2a"
  sha256 = "a42fec3d98cf6a5677e3d48cb0652d1a409d882413c999e9a83f969394750d2a"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_ovpn" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:f94245d86ec760e4a8d09a2bc0d90ae8602e27beed9be480346b4d95c00029cd"
  sha256 = "f94245d86ec760e4a8d09a2bc0d90ae8602e27beed9be480346b4d95c00029cd"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_tengine" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:12ea560d4d02e32e892ea38c4bd00857088145655ee7a532ff6c79d0f6cf3898"
  sha256 = "12ea560d4d02e32e892ea38c4bd00857088145655ee7a532ff6c79d0f6cf3898"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_portal" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3388fa5a6541c45c2adfd97a689c33004eb6cb210a997ed7eed73d4f7a0075d9"
  sha256 = "3388fa5a6541c45c2adfd97a689c33004eb6cb210a997ed7eed73d4f7a0075d9"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_db_portal" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  sha256 = "d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_supplier" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:319b44606fc50698a361f5d4d6170751ebc29df2bd864312c0f796b5e58122a6"
  sha256 = "319b44606fc50698a361f5d4d6170751ebc29df2bd864312c0f796b5e58122a6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_honeypot_dmz" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  sha256 = "f74e6bb3522beab674363db533d1f41dc4dd31854c3cd46faad38e2b88383b7b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_clamav_dmz" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3b6de2795fdcef94c195c95a450895f567e3c2673971395cd5e386a4f42517aa"
  sha256 = "3b6de2795fdcef94c195c95a450895f567e3c2673971395cd5e386a4f42517aa"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_oa" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  sha256 = "3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_db_office" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  sha256 = "d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sso" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:e69a746398e065474ec85d6eaff9cf09dbd478c88194b811be952dfc7bb07086"
  sha256 = "e69a746398e065474ec85d6eaff9cf09dbd478c88194b811be952dfc7bb07086"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_fileserver" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:15c10b47f5212b1fd139d9ff0a872e3d98aac7c24757df44ca06904aff081540"
  sha256 = "15c10b47f5212b1fd139d9ff0a872e3d98aac7c24757df44ca06904aff081540"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_ticket" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  sha256 = "3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_wiki" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  sha256 = "3d96fbaf786d3b8aaf3b5b46f055626716c877c81ad3e4bd457bfa690a3d767b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_honeypot_office" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:7b93cd2d400ae3337eedb82489dbc5dcad9168fef9f4eb4e5c53bc3fb8ce9782"
  sha256 = "7b93cd2d400ae3337eedb82489dbc5dcad9168fef9f4eb4e5c53bc3fb8ce9782"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_gogs" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:954aec67ae6c33398ae3045604a344e659d9d65ab319dd0047d5164dfa1a8f89"
  sha256 = "954aec67ae6c33398ae3045604a344e659d9d65ab319dd0047d5164dfa1a8f89"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_jenkins" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:c13536c306f830c613419b693a6cacff196fcd70886cecea4d43e247eef15384"
  sha256 = "c13536c306f830c613419b693a6cacff196fcd70886cecea4d43e247eef15384"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_ci_build" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:43585a6f3f2488b08fc78c183b59b2dfa7c117b5ba4b99875641dadb4f4bb3af"
  sha256 = "43585a6f3f2488b08fc78c183b59b2dfa7c117b5ba4b99875641dadb4f4bb3af"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_ci_release" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:43585a6f3f2488b08fc78c183b59b2dfa7c117b5ba4b99875641dadb4f4bb3af"
  sha256 = "43585a6f3f2488b08fc78c183b59b2dfa7c117b5ba4b99875641dadb4f4bb3af"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_langflow" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:720e7bb2a73449d3580c5c8fc1a1a2086fe9587fdb6d11a943735b823a120dae"
  sha256 = "720e7bb2a73449d3580c5c8fc1a1a2086fe9587fdb6d11a943735b823a120dae"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_nexus" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:6c9f40ccb3a53d9303611e3516b4ca1678d61f3f448afb167ab2eda728af4149"
  sha256 = "6c9f40ccb3a53d9303611e3516b4ca1678d61f3f448afb167ab2eda728af4149"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_honeypot_dev" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:2b3a45111920e6ab9d73403ed27ac2953d9c9c77efd1da80a82fab1bc5703368"
  sha256 = "2b3a45111920e6ab9d73403ed27ac2953d9c9c77efd1da80a82fab1bc5703368"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_app1" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:0b5ade7ee8a6e77c79d7658e2b25bdf528bf4c1eed19a5d8fa33d11ecb25a9c5"
  sha256 = "0b5ade7ee8a6e77c79d7658e2b25bdf528bf4c1eed19a5d8fa33d11ecb25a9c5"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_app2" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3ec76b7efe74bd13bca50db27abd1cb5f6bc39322e6ba7356f2cc0599fa2e912"
  sha256 = "3ec76b7efe74bd13bca50db27abd1cb5f6bc39322e6ba7356f2cc0599fa2e912"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_kkfileview" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:c30374771d618859a32ecf4fbe984063d70e941060bbe67fd3ac35dd2a250d4b"
  sha256 = "c30374771d618859a32ecf4fbe984063d70e941060bbe67fd3ac35dd2a250d4b"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_bastion" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:8002b952f0f855ee4f1e7c505c5dc774d58eaf016c8b2991117efffe6f0643bf"
  sha256 = "8002b952f0f855ee4f1e7c505c5dc774d58eaf016c8b2991117efffe6f0643bf"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_metabase" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:14d4f104060d50fa4f5ed7d3a49b0b8bf3bfac1da63439eea96009a52a590a23"
  sha256 = "14d4f104060d50fa4f5ed7d3a49b0b8bf3bfac1da63439eea96009a52a590a23"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_db_metabase" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:91071060843add5584038eb2e62d4bdb873c65e3691d54448b5b0ec30a806eb1"
  sha256 = "91071060843add5584038eb2e62d4bdb873c65e3691d54448b5b0ec30a806eb1"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_db_core" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  sha256 = "d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_backup" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:0d99c18a68b53146ec77d93c95264835b3d88d2e894aef1515aa09767b2877b1"
  sha256 = "0d99c18a68b53146ec77d93c95264835b3d88d2e894aef1515aa09767b2877b1"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_audit_export" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:10a0725cfbdcefcc5ee89a4fad95f3f4b403460aaab739e8283c7805d0eed40e"
  sha256 = "10a0725cfbdcefcc5ee89a4fad95f3f4b403460aaab739e8283c7805d0eed40e"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_honeypot_core" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:2b3a45111920e6ab9d73403ed27ac2953d9c9c77efd1da80a82fab1bc5703368"
  sha256 = "2b3a45111920e6ab9d73403ed27ac2953d9c9c77efd1da80a82fab1bc5703368"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_db_old" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  sha256 = "d3693ec94093fa821328eff08a0f19dedca5045b4f4950244ff446b8d8562221"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_mgt" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:dafcb6a4e30a0a4e917977bdbec09f97d18b924c847e859da490a9cf87c30a0a"
  sha256 = "dafcb6a4e30a0a4e917977bdbec09f97d18b924c847e859da490a9cf87c30a0a"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_detect" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:875eff1ab309468495f2661538f99537dd518e2304e8e7c20248a766ddae9d85"
  sha256 = "875eff1ab309468495f2661538f99537dd518e2304e8e7c20248a766ddae9d85"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_pg" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:b201f18c5905dd0ee13bfdc69bfffb76bb8a1616b5e1dcd7d3bd1906feede47d"
  sha256 = "b201f18c5905dd0ee13bfdc69bfffb76bb8a1616b5e1dcd7d3bd1906feede47d"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_luigi" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:4ca4b13dacece3a669f605b83be0f07217fe1d1ad14365acea975e2dbe425c8e"
  sha256 = "4ca4b13dacece3a669f605b83be0f07217fe1d1ad14365acea975e2dbe425c8e"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_fvm" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:2aa77fd3ae0d9d8c494538825a982e219540fa11ae29a147a09adc17b41b68d8"
  sha256 = "2aa77fd3ae0d9d8c494538825a982e219540fa11ae29a147a09adc17b41b68d8"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "lp_sl_chaos" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:73c6a22c24335af461c3023adea0fc2377d94e695d719a79660b6a55f6a44245"
  sha256 = "73c6a22c24335af461c3023adea0fc2377d94e695d719a79660b6a55f6a44245"
  architecture = "amd64"
  guest_family = "linux"
}
