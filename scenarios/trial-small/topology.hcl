substrate "docker" { alias = "local" }

resource "sysbox_network" "trial" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
  nat  = true
}

resource "sysbox_image" "service" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "python:3.13-alpine"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "gateway" {
  substrate = substrate.docker.local
  image = sysbox_image.service.id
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
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_30}"
  }
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
}
