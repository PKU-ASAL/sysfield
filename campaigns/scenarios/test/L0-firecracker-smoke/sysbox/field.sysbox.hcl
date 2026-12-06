# L0 is intentionally a single NIC, single VM topology. The current Firecracker
# provider supports one network namespace per VM; do not add a second link here.
substrate "firecracker" {
  alias = "fc"
}

variable "team_index" {
  type = number
}

resource "sysbox_kernel" "fc_510" {
  substrate    = substrate.firecracker.fc
  source       = "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.14/x86_64/vmlinux-5.10.245"
  sha256       = "643096c1fabf0fbbda1d03c100b9e86b4e6965fd5a01d3c6fb9e8c0ecb7fbfc9"
  architecture = "amd64"
}

resource "sysbox_image" "rootfs" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/ubuntu-24.04.ext4"
  sha256       = "805817d12bb6b341bec3fd38a9223dcacd71f5a4785a58e951d78ebe655c897f"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_network" "uplink" {
  # /12 split into /24s: independent CIDR for every persisted team_index.
  cidr = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  nat = false
  root_address = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 254)}/24"
}

resource "sysbox_node" "vm" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.rootfs.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    ssh_user     = "root"
    ssh_pass     = "root"
    allow_direct = true
  }

  link "uplink" {
    network = sysbox_network.uplink.id
    ip      = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "set -eu; mkdir -p /opt/sysfield; printf 'ok\\n' > /opt/sysfield/healthz"]
    shell = "none"
  }

  # Guest systemd owns the service so the provisioner can return and Apply finish.
  provisioner "exec" {
    program = "systemd-run"
    args    = ["--unit=sysfield-l0-http", "--collect", "--property=Type=exec", "python3", "-m", "http.server", "8080", "--bind", "0.0.0.0", "--directory", "/opt/sysfield"]
    shell   = "none"
  }
}

# A provider-ready process is not automatically an application-ready service.
# Keep L0 readiness provider-neutral by probing inside the guest over Sysbox's
# vsock execution channel; SLA can independently perform the external probe.
check "vm_health" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.vm.id
    timeout = 30
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 15); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 1; done; exit 1"]
  }

  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "L0 Firecracker HTTP health endpoint is not ready"
  }
}

output "vm_ip" {
  value       = cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)
  description = "Operator-only L0 health endpoint address"
}
