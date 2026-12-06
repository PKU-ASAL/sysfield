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
  sha256       = "46b40466f4fe227a30f6869f99dffe0f4952d3fc4505bdb0a0e3ed7471b2c6f9"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_network" "uplink" {
  cidr = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  nat = false
  root_address = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 254)}/24"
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
    args    = ["-c", "set -eu; install -d -m 0755 /opt/sysfield/public"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/webapp.py"
    destination = "/opt/sysfield/webapp.py"
  }

  provisioner "file" {
    source      = "files/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }

  provisioner "file" {
    source      = "files/guest-hardening.sh"
    destination = "/opt/sysfield/guest-hardening.sh"
  }

  provisioner "file" {
    source      = "files/public/readme.txt"
    destination = "/opt/sysfield/public/readme.txt"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "set -eu; chmod 0755 /opt/sysfield /opt/sysfield/public; chmod 0644 /opt/sysfield/webapp.py /opt/sysfield/public/readme.txt"]
    shell   = "none"
  }

  # Sysbox-init/vsock remains available; contestant SSH must not bypass L1.
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["/opt/sysfield/guest-hardening.sh"]
    shell   = "none"
  }

  # The platform derives a per-assignment canary. Do not put flag plaintext in
  # the image, HCL state, outputs, repository, or participant-facing metadata.
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      FLAG = "secret://input/flag"
    }
    shell = "none"
  }

  # Guest systemd owns the long-lived service so Apply can finish.
  provisioner "exec" {
    program = "systemd-run"
    args    = ["--unit=sysfield-l1-web", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/webapp.py"]
    shell   = "none"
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
