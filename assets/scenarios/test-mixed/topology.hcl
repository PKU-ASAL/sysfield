substrate "docker" { alias = "local" }
substrate "firecracker" { alias = "local" }
substrate "libvirt" { alias = "local" }

locals {
  rootfs_path = env_optional("SYSBOX_ROOTFS") != "" ? env_optional("SYSBOX_ROOTFS") : (env_optional("SYSBOX_CACHE") != "" ? "${env_optional("SYSBOX_CACHE")}/rootfs/ubuntu-24.04.ext4" : "${env_optional("HOME")}/.cache/sysbox/rootfs/ubuntu-24.04.ext4")
  qcow2_path = env_optional("SYSBOX_QCOW2") != "" ? env_optional("SYSBOX_QCOW2") : (env_optional("SYSBOX_CACHE") != "" ? "${env_optional("SYSBOX_CACHE")}/libvirt/ubuntu-24.04-server-cloudimg-amd64-20260615.img" : "${env_optional("HOME")}/.cache/sysbox/libvirt/ubuntu-24.04-server-cloudimg-amd64-20260615.img")
}

resource "sysbox_kernel" "linux" {
  substrate = substrate.firecracker.local
  source = "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.14/x86_64/vmlinux-5.10.245"
  architecture = "amd64"
  sha256 = "643096c1fabf0fbbda1d03c100b9e86b4e6965fd5a01d3c6fb9e8c0ecb7fbfc9"
}
resource "sysbox_image" "docker" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "python:3.13-bookworm"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "microvm" {
  substrate = substrate.firecracker.local
  kind = "rootfs"
  source = local.rootfs_path
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "vm" {
  substrate = substrate.libvirt.local
  kind = "qcow2"
  source = local.qcow2_path
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_network" "trial" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
}

resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP}"
  }
}
resource "sysbox_node" "public" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_20}"
  }
}
resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_30}"
  }
}
resource "sysbox_node" "api" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_40}"
  }
}
resource "sysbox_node" "queue" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_50}"
  }
}
resource "sysbox_node" "logging" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  vcpus = 1
  memory = "256"
  provider "docker" {
    command = ["sh", "-c", "while true; do sleep 3600; done"]
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_60}"
  }
}
resource "sysbox_node" "worker" {
  substrate = substrate.firecracker.local
  image = sysbox_image.microvm.id
  vcpus = 1
  memory = "512"
  provider "firecracker" {
    kernel = sysbox_kernel.linux.id
    allow_direct = true
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_70}"
  }
}
resource "sysbox_node" "database" {
  substrate = substrate.firecracker.local
  image = sysbox_image.microvm.id
  vcpus = 1
  memory = "512"
  provider "firecracker" {
    kernel = sysbox_kernel.linux.id
    allow_direct = true
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_80}"
  }
}
resource "sysbox_node" "monitor" {
  substrate = substrate.firecracker.local
  image = sysbox_image.microvm.id
  vcpus = 1
  memory = "512"
  provider "firecracker" {
    kernel = sysbox_kernel.linux.id
    allow_direct = true
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_90}"
  }
}
resource "sysbox_node" "legacy" {
  substrate = substrate.libvirt.local
  image = sysbox_image.vm.id
  vcpus = 1
  memory = "1024"
  provider "libvirt" {
    network_init = "cloud_init"
    vcpus = 1
    memory = "1024"
    ssh_user = "ubuntu"
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_100}"
  }
}

resource "sysbox_firewall" "api_input" {
  attach_to       = sysbox_node.api.id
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

  rule "allow_api_service" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["127.0.0.0/8", "${CYBERFIELD_INSTANCE_HOST_30}/32", "${CYBERFIELD_INSTANCE_HOST_40}/32"]
    destination_ports = ["8103"]
    states            = ["new"]
    verdict           = "accept"
  }
}
