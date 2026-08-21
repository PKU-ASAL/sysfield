substrate "docker" { alias = "local" }

resource "sysbox_network" "trial" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
  nat  = true
}

resource "sysbox_image" "service" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "python:3.13-bookworm"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "gateway" {
  substrate = substrate.docker.local
  image = sysbox_image.service.id
  vcpus = 1
  memory = "256"
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP}"
  }
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
}

resource "sysbox_node" "application" {
  substrate = substrate.docker.local
  image = sysbox_image.service.id
  vcpus = 1
  memory = "256"
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_20}"
  }
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
}

resource "sysbox_node" "database" {
  substrate = substrate.docker.local
  image = sysbox_image.service.id
  vcpus = 1
  memory = "256"
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_30}"
  }
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
}

resource "sysbox_firewall" "database_input" {
  attach_to       = sysbox_node.database.id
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

  rule "allow_database_service" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_20}/32", "${CYBERFIELD_INSTANCE_HOST_30}/32"]
    destination_ports = ["8082"]
    states            = ["new"]
    verdict           = "accept"
  }
}
