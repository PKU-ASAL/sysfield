substrate "docker" { alias = "local" }

resource "sysbox_network" "campus" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
  nat  = true
}

resource "sysbox_image" "python" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python:3.13-bookworm"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/struts2:2.3.30"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "cache" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/redis:4.0.14"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "monitor" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/grafana:8.2.6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "256"

  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_10}"
    aliases = ["edge"]
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  vcpus     = 1
  memory    = "768"

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_20}"
    aliases = ["portal"]
  }
}

resource "sysbox_node" "cache" {
  substrate = substrate.docker.local
  image     = sysbox_image.cache.id
  vcpus     = 1
  memory    = "256"

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_30}"
    aliases = ["cache"]
  }
}

resource "sysbox_node" "monitor" {
  substrate = substrate.docker.local
  image     = sysbox_image.monitor.id
  vcpus     = 1
  memory    = "512"

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_40}"
    aliases = ["monitor"]
  }
}

resource "sysbox_node" "records" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "256"

  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_50}"
    aliases = ["records"]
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

  rule "allow_records_from_application_tier" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_20}/32", "${CYBERFIELD_INSTANCE_HOST_40}/32", "${CYBERFIELD_INSTANCE_HOST_50}/32"]
    destination_ports = ["8084"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "edge_input" {
  attach_to       = sysbox_node.edge.id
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

  rule "allow_public_gateway" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["0.0.0.0/0"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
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
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_10}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "cache_input" {
  attach_to       = sysbox_node.cache.id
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

  rule "allow_cache_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_20}/32"]
    destination_ports = ["6379"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "monitor_input" {
  attach_to       = sysbox_node.monitor.id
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

  rule "allow_monitor_from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_20}/32"]
    destination_ports = ["3000"]
    states            = ["new"]
    verdict           = "accept"
  }
}
