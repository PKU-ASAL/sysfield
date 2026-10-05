# L1 inherits the L0 single-NIC Firecracker topology. Keep the verified base
# rootfs immutable: Sysbox creates a distinct writable instance for each team.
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
  source       = "/var/lib/sysbox/vm-artifacts/l1-firecracker-web.ext4"
  sha256       = "18132fc879c5bc5bf29c465ff3fac3b8f3829128df1539207fad74cd6ad9f7f2"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_network" "uplink" {
  cidr = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  nat  = true
}

resource "sysbox_node" "web" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.rootfs.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    # This pinned guest uses sysbox-init/vsock. Do not ship static SSH fallback
    # credentials in a participant-facing scenario revision.
    allow_direct = true
  }

  link "uplink" {
    network = sysbox_network.uplink.id
    ip      = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "set -eu; install -d -m 0755 /opt/cyberfield/public"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/webapp.py"
    destination = "/opt/cyberfield/webapp.py"
  }

  provisioner "file" {
    source      = "files/flaglization.sh"
    destination = "/opt/cyberfield/flaglization.sh"
  }

  provisioner "file" {
    source      = "files/guest-hardening.sh"
    destination = "/opt/cyberfield/guest-hardening.sh"
  }

  provisioner "file" {
    source      = "files/public/readme.txt"
    destination = "/opt/cyberfield/public/readme.txt"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "set -eu; chmod 0755 /opt/cyberfield /opt/cyberfield/public; chmod 0644 /opt/cyberfield/webapp.py /opt/cyberfield/public/readme.txt"]
    shell   = "none"
  }

  # Sysbox-init/vsock remains available; contestant SSH must not bypass L1.
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/cyberfield/guest-hardening.sh"]
    shell   = "none"
  }

  # The platform derives a per-assignment canary. Do not put flag plaintext in
  # the image, HCL state, outputs, repository, or participant-facing metadata.
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/cyberfield/flaglization.sh"]
    environment = {
      FLAG = "secret://input/flag"
    }
    shell = "none"
  }

  # Managed background exec survives the provisioner request's vsock lifetime.
  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/cyberfield/webapp.py"]
    shell      = "none"
    background = true
  }
}

check "web_health" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.web.id
    timeout = 30
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 15); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 1; done; exit 1"]
  }

  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "L1 Firecracker web service is not ready"
  }
}

output "web_ip" {
  value       = cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)
  description = "Operator-only L1 service address"
}
