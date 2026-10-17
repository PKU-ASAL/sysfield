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
  clamav_off   = cidrhost(local.office, 9)
  ovpn_office  = cidrhost(local.office, 10)
  # dev
  gogs         = cidrhost(local.dev, 2)
  jenkins_dev  = cidrhost(local.dev, 3)
  langflow     = cidrhost(local.dev, 4)
  nexus        = cidrhost(local.dev, 5)
  honeypot_dev = cidrhost(local.dev, 6)
  gw_dev       = cidrhost(local.dev, 14)
  # prodacc
  app1         = cidrhost(local.prodacc, 2)
  jenkins_prod = cidrhost(local.prodacc, 3)
  gw_prodacc   = cidrhost(local.prodacc, 6)
  # prodsvc
  app2         = cidrhost(local.prodsvc, 2)
  kkfileview   = cidrhost(local.prodsvc, 3)
  bastion_prod = cidrhost(local.prodsvc, 4)
  metabase     = cidrhost(local.prodsvc, 5)
  db_metabase  = cidrhost(local.prodsvc, 6)
  clamav_prod  = cidrhost(local.prodsvc, 7)
  gw_prodsvc   = cidrhost(local.prodsvc, 14)
  # core
  db_core      = cidrhost(local.core, 2)
  backup       = cidrhost(local.core, 3)
  audit_export = cidrhost(local.core, 4)
  honeypot_core= cidrhost(local.core, 5)
  clamav_core  = cidrhost(local.core, 6)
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

resource "sysbox_image" "ovpn" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:5e98242fa25a2a6220139debf72585d41ef14336d9336d15bc11aa4d4105e9b9"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "router" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:23bfc21fd6c87651449bee01899cec99f5b5eeea492adc4faf7ec729d9274312"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "edgepanel" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:a6a320ee1966009a63a83e73427f3bf18ae3e462c8f3e841706e062dd3bfdd50"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "tengine" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:21c248e2b4e376841c9fe709682e12c8529c8358dc317a85a75e098a5b4777c7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "slmgt" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:9362d3770c5ed6c9f0ac9c6d51deb53d3bed86b6b84172daada8c78e6a869669"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "sldetect" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:af43bd3023e9fe59763e0aadf1fe2a2ba9675d10f5d1a3358f109405d0768eb9"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "slpg" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:705da29270c8d97acb7698b1d57dd0146291e8bfeadee529f0520b18905c9ef2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "slluigi" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:9e8d23640d2a3ff316e95d5227ec2d8c03399af6ae89757a730cb4a8144e2313"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "slfvm" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:03b9ccccd87da87eecb30cba4c0cccefd15e32496c1d9ff9b4e685a572f3c6b1"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "slchaos" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:61da5387ab10003a523b75ca1f0a382b9de7880c61423b00e59e08614bcfa4d7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "nginx" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:a6966a7c0aaced93ab5241737ed5b4a7221b3dd8560fa7652e02ff8beae7fa06"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "workstation" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:8d146f52653fe29ad6c92986a039707f9fb068a4b9e7485f0a1cffed622f0e94"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:b65ba73a2935ae01da09bafeaf09d6aeb13251a2aae485a59205f7c283a05333"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "mysql84" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:1aedb1f2610656b68d898af5e909730aa0f9cc65ace2b9e8883a0e4e89a7c944"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "supplier" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:34d7f1d0126636385da762585fee61b07e2b562d538fd26f30710152997b9df4"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "oa" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:94a5dd559d245ac19fdbd64613cc738d867e99e24801d1a8e21c66c96d59cef8"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "keycloak" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:6e429629958252b023aa7824d19bc02868b4728c2421e01b77053b0c1065cd13"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "fileserver" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:cd6bc89cbdb3032a3e3dac28e4bfff8c094e11d586da7d9af57606e8bcf35557"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "cowrie" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:76b4e470131b84519c1b60902c0659eecf52e880424b2d2bd3daf30c336504d0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "opencanary" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:3ea22494a8be37d5502f870e06fbd04ac1f318ef3159dfc9c7e5952ea28881cf"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "gogs" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:fbafaa9f076b108a1a5a677c79fa8a0ecc31c830e98a9cdf718c8799d9306292"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "jenkins" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:f2432d373512ee4b7a86112583dd89b86d18207b79bb17c0929915e72a6d8d09"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "langflow" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:8d13e1a116ce2b32b34c83404c499248f3c08d0380f64572e26a6e286a7c8467"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "nexus" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:38b47bf3f21eda243a99444da9ebd36d69ea9c6253bc0140252542b7af7dc5a2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "appslim" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:4103b6b87575faf96a70db989b0fdfb2e246a5a9ce7d99aaae5ebe07f01eb2b7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "app2" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:fa4dd8b57dcc3a713b6e52273562a5fe909735ed0127a4205ea2c901c80a65fb"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "kkfileview" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:4c3961273b6c39c472358bd0518edaf262d032659b2e8ae0f40db1d46e26c707"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "bastion" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:76a6569b0efd78df274fb22f3ed820edb1c5f25898ad4c7aea0eaa84902657dc"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "metabase" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:7a9ad81ce6c7f6d8ddecd61b9f0d26615a4cac09cc6d33e76b6e7abe71d018f2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "pg16" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:6ae1310a793b61af4f8e6decd551cd4f30d50acf00527f32db1f6645c0a080f2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "backup" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:77d2c61e27d75c6cd85034d8bb3e0a138abe5ddba6f971ef06e203aca95082a7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "flagd" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:cb75bc4e43326797bfad8e0f885ebff717b056e5885c06f6c6683c81482f29df"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "clamav" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "ghcr.io/fwhong/cyberfield-l3-manufacturing@sha256:1a223d99315f30e6d19e7ade30217909cd81154f6fc2ad429c2b23f1f94b88c6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_router" "gw_edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.router.id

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
  image     = sysbox_image.router.id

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
  rule "app1_to_clamav_prod" {
    direction = "forward"
    protocol  = "tcp"
    source_cidrs      = ["${local.app1}/32"]
    destination_cidrs = ["${local.clamav_prod}/32"]
    destination_ports = ["3311"]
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
  image     = sysbox_image.edgepanel.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "news-static" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "legacy-404" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "monitor-demo" {
  substrate = substrate.docker.local
  image     = sysbox_image.workstation.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 3000 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "ovpn" {
  substrate = substrate.docker.local
  image     = sysbox_image.ovpn.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"ext\" udp dport 1194 counter accept;\n counter; }\n\n chain forward { type filter hook forward priority -5; policy drop; ct state established,related accept; iifname \"tun0\" oifname \"office\" ip saddr ${local.vpn} ip daddr ${local.office} counter accept; counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "tengine" {
  substrate = substrate.docker.local
  image     = sysbox_image.tengine.id
  vcpus     = 2
  memory    = "1024"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"ext\" ip saddr  { ${local.entry}, ${local.ext} } tcp dport { 80, 443 } counter accept;\n iifname \"waf\" ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  vcpus     = 1
  memory    = "1024"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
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
}

resource "sysbox_node" "db-portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  vcpus     = 1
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
    command = ["mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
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
  image     = sysbox_image.supplier.id
  vcpus     = 1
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
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dmz} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-dmz" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dmz} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "clamav-dmz" {
  substrate = substrate.docker.local
  image     = sysbox_image.clamav.id
  vcpus     = 1
  memory    = "2048"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.portal}, ${local.supplier} } tcp dport { 3311 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "oa" {
  substrate = substrate.docker.local
  image     = sysbox_image.oa.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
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
}

resource "sysbox_node" "db-office" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  vcpus     = 1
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
    command = ["mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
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
  image     = sysbox_image.keycloak.id
  vcpus     = 2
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "fileserver" {
  substrate = substrate.docker.local
  image     = sysbox_image.fileserver.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80, 139, 445 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.office-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "ticket" {
  substrate = substrate.docker.local
  image     = sysbox_image.oa.id
  vcpus     = 1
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 80 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "wiki" {
  substrate = substrate.docker.local
  image     = sysbox_image.oa.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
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
}

resource "sysbox_node" "honeypot-office" {
  substrate = substrate.docker.local
  image     = sysbox_image.cowrie.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.office} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "clamav-office" {
  substrate = substrate.docker.local
  image     = sysbox_image.clamav.id
  vcpus     = 1
  memory    = "2048"

  link "office" {
    network = sysbox_network.office.id
    ip      = "${local.clamav_off}/28"
  }

  env = {
    SELF_IP = "${local.clamav_off}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "clamav-office"
    SERVICE_CMD = "clamd --foreground -c /etc/clamav/clamd.conf"
    SERVICE_AUX = "python3 /srv/fmon/fmon.py"
  }

  provisioner "file" {
    source      = "files/clamav-office.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.fileserver} tcp dport { 3311 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "gogs" {
  substrate = substrate.docker.local
  image     = sysbox_image.gogs.id
  vcpus     = 1
  memory    = "1024"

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
    SERVICE_AUX = "sh /tmp/hook-watchdog.sh"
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
  provisioner "file" {
    source      = "files/hook-watchdog.sh"
    destination = "/tmp/hook-watchdog.sh"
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.dev}, ${local.supplier} } tcp dport { 3000, 22 } counter accept;\n ip saddr ${local.dev} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dmz-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "jenkins" {
  substrate = substrate.docker.local
  image     = sysbox_image.jenkins.id
  vcpus     = 2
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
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
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"dev\" ip saddr ${local.dev} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "langflow" {
  substrate = substrate.docker.local
  image     = sysbox_image.langflow.id
  vcpus     = 2
  memory    = "2048"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.dev}, ${local.supplier} } tcp dport { 7860 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "nexus" {
  substrate = substrate.docker.local
  image     = sysbox_image.nexus.id
  vcpus     = 1
  memory    = "2048"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dev} tcp dport { 8081 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-dev" {
  substrate = substrate.docker.local
  image     = sysbox_image.opencanary.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.dev} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "app1" {
  substrate = substrate.docker.local
  image     = sysbox_image.appslim.id
  vcpus     = 1
  memory    = "512"

  link "prodacc" {
    network = sysbox_network.prodacc.id
    ip      = "${local.app1}/29"
    gw = "${local.gw_prodacc_ip}"
  }

  env = {
    SELF_IP = "${local.app1}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "app1"
    SERVICE_CMD = "valve-agent"
    SERVICE_AUX = "/usr/sbin/sshd -D -e"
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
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
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.jenkins_prod} tcp dport { 22, 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.prod-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "app2" {
  substrate = substrate.docker.local
  image     = sysbox_image.app2.id
  vcpus     = 1
  memory    = "1024"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.prod-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "kkfileview" {
  substrate = substrate.docker.local
  image     = sysbox_image.kkfileview.id
  vcpus     = 2
  memory    = "2048"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 8012 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "bastion" {
  substrate = substrate.docker.local
  image     = sysbox_image.bastion.id
  vcpus     = 1
  memory    = "512"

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
  provisioner "file" {
    source      = "files/probe-http.b64"
    destination = "/tmp/probe-http.b64"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n iifname \"prodsvc\" ip saddr ${local.app1} tcp dport { 8080, 8081 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "metabase" {
  substrate = substrate.docker.local
  image     = sysbox_image.metabase.id
  vcpus     = 2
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
    SERVICE_CMD = "echo 127.0.0.1 $(hostname) >> /etc/hosts;java -jar /app/metabase.jar"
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.app1} tcp dport { 3000 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.dev-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "db-metabase" {
  substrate = substrate.docker.local
  image     = sysbox_image.pg16.id
  vcpus     = 1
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

resource "sysbox_node" "clamav-prod" {
  substrate = substrate.docker.local
  image     = sysbox_image.clamav.id
  vcpus     = 1
  memory    = "2048"

  link "prodsvc" {
    network = sysbox_network.prodsvc.id
    ip      = "${local.clamav_prod}/28"
    gw = "${local.gw_prodsvc_ip}"
  }

  env = {
    SELF_IP = "${local.clamav_prod}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "clamav-prod"
    SERVICE_CMD = "clamd --foreground -c /etc/clamav/clamd.conf"
    SERVICE_AUX = "python3 /srv/fmon/fmon.py"
  }

  provisioner "file" {
    source      = "files/clamav-prod.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.app1}, ${local.kkfileview} } tcp dport { 3311 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "db-core" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  vcpus     = 1
  memory    = "1536"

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
    command = ["mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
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
  image     = sysbox_image.backup.id
  vcpus     = 1
  memory    = "1024"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.bastion_core} tcp dport { 22 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "audit-export" {
  substrate = substrate.docker.local
  image     = sysbox_image.flagd.id
  vcpus     = 1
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.core} tcp dport { 8443 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    environment = {
      ROUND_SEED = "${var.root-flag}"
    }
    shell = "none"
  }
}

resource "sysbox_node" "honeypot-core" {
  substrate = substrate.docker.local
  image     = sysbox_image.opencanary.id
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.core}, ${local.kkfileview} } tcp dport { 8080 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/honeypot-egress.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "clamav-core" {
  substrate = substrate.docker.local
  image     = sysbox_image.clamav.id
  vcpus     = 1
  memory    = "2048"

  link "core" {
    network = sysbox_network.core.id
    ip      = "${local.clamav_core}/28"
    gw = "${local.gw_core_ip}"
  }

  env = {
    SELF_IP = "${local.clamav_core}"
    JAVA_TOOL_OPTIONS = "-Djava.net.preferIPv4Stack=true"
    NODE_NAME = "clamav-core"
    SERVICE_CMD = "clamd --foreground -c /etc/clamav/clamd.conf"
    SERVICE_AUX = "python3 /srv/fmon/fmon.py"
  }

  provisioner "file" {
    source      = "files/clamav-core.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr  { ${local.backup}, ${local.audit_export} } tcp dport { 3311 } counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "db-old" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql84.id
  vcpus     = 1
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
    command = ["mysqld", "--innodb-use-native-aio=0", "--bind-address=0.0.0.0", "--mysqlx-bind-address=0.0.0.0"]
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
  image     = sysbox_image.slmgt.id
  vcpus     = 1
  memory    = "1024"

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
    MGT_GRPC_TOKEN = "manufacturing-lab-control-token-2026"
    MGT_PG = "postgres://safeline-ce:WintershieldPg2026@${local.sl_pg}/safeline-ce?sslmode=disable"
    SERVICE_CMD = "/docker-entrypoint.sh /bin/sh -c \"sh /app/entrypoint.sh\""
  }

  provisioner "file" {
    source      = "files/sl-mgt.sh"
    destination = "/tmp/bootstrap.sh"
  }

  provisioner "file" {
    source = "files/probe-service.b64"
    destination = "/tmp/probe-service.b64"
  }

  provider "docker" {
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "sl-detect" {
  substrate = substrate.docker.local
  image     = sysbox_image.sldetect.id
  vcpus     = 2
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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "sl-pg" {
  substrate = substrate.docker.local
  image     = sysbox_image.slpg.id
  vcpus     = 1
  memory    = "1024"

  link "waf" {
    network = sysbox_network.waf.id
    ip      = "${local.sl_pg}/28"
  }

  env = {
    NODE_NAME = "sl-pg"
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

  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "sl-luigi" {
  depends_on = [sysbox_node.sl-pg.id, sysbox_node.sl-mgt.id]
  substrate = substrate.docker.local
  image     = sysbox_image.slluigi.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "sl-fvm" {
  substrate = substrate.docker.local
  image     = sysbox_image.slfvm.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "sl-chaos" {
  depends_on = [sysbox_node.sl-pg.id]
  substrate = substrate.docker.local
  image     = sysbox_image.slchaos.id
  vcpus     = 1
  memory    = "512"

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
    entrypoint = []
    command    = ["/bin/sh", "/tmp/bootstrap.sh"]
  }
  provisioner "exec" {
    program = "/bin/sh"
    args = ["-ec", "cat > /tmp/ws-input.nft <<'NFT'\ntable ip ws_input {\n chain input { type filter hook input priority -5; policy drop; iifname \"lo\" accept; ct state established,related accept;\n ip saddr ${local.waf} counter accept;\n counter; }\n}\nNFT\n/opt/ws-init/network.sh\n/opt/ws-init/services.sh"]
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
check "clamav_office_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-office.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-clamav_office_service; chmod +x /tmp/probe-clamav_office_service; /tmp/probe-clamav_office_service http://127.0.0.1:3311/PING"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-office service not ready"
  }
}
check "clamav_prod_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-prod.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-clamav_prod_service; chmod +x /tmp/probe-clamav_prod_service; /tmp/probe-clamav_prod_service http://127.0.0.1:3311/PING"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-prod service not ready"
  }
}
check "clamav_core_service" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-core.id
    timeout = 400
    argv = ["/bin/sh", "-c", "base64 -d /tmp/probe-service.b64 > /tmp/probe-clamav_core_service; chmod +x /tmp/probe-clamav_core_service; /tmp/probe-clamav_core_service http://127.0.0.1:3311/PING"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-core service not ready"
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
    argv    = ["/bin/sh", "-c", "ls /proc/*/cmdline 2>/dev/null | xargs -r grep -l php-fpm 2>/dev/null | head -1 | grep -q . && php -r 'exit(ini_get(\"register_argc_argv\")?0:1);' 2>/dev/null || exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal_pearcmd_sapi 未就绪（php-fpm 进程 + register_argc_argv=On 是 pearcmd 链前提）"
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

check "network_clamav_office" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-office.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-office network isolation not ready"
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

check "network_clamav_prod" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-prod.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-prod network isolation not ready"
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

check "network_clamav_core" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.clamav-core.id
    timeout = 30
    argv = ["/bin/sh", "-ec", "/opt/ws-net/nft list table ip ws_input | grep -q 'policy drop' && /opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "clamav-core network isolation not ready"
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
