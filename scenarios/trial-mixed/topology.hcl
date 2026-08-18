substrate "docker" { alias = "local" }
substrate "firecracker" { alias = "local" }
substrate "libvirt" { alias = "local" }

resource "sysbox_kernel" "linux" {
  substrate = substrate.firecracker.local
  source = env("SYSBOX_KERNEL")
  architecture = "amd64"
}
resource "sysbox_image" "docker" {
  substrate = substrate.docker.local
  kind = "oci"
  source = "alpine:3.20"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "microvm" {
  substrate = substrate.firecracker.local
  kind = "rootfs"
  source = env("SYSBOX_ROOTFS")
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_image" "vm" {
  substrate = substrate.libvirt.local
  kind = "qcow2"
  source = env("SYSBOX_QCOW2")
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_network" "trial" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
}

resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP}"
  }
}
resource "sysbox_node" "public" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_20}"
  }
}
resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_30}"
  }
}
resource "sysbox_node" "api" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_40}"
  }
}
resource "sysbox_node" "queue" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_50}"
  }
}
resource "sysbox_node" "logging" {
  substrate = substrate.docker.local
  image = sysbox_image.docker.id
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_60}"
  }
}
resource "sysbox_node" "worker" {
  substrate = substrate.firecracker.local
  image = sysbox_image.microvm.id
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
  provider "libvirt" {
    network_init = "preconfigured"
    vcpus = 1
    memory = "1024"
    ssh_user = "sysbox"
  }
  link "trial" {
    network = sysbox_network.trial.id
    ip = "${CYBERFIELD_INSTANCE_IP_100}"
  }
}
