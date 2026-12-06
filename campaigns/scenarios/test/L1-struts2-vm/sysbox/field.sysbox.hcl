# VM port of test-L1-struts2-rce. The guest rootfs contains an export of the
# original vulhub/struts2:2.3.30 image; its original entrypoint runs in chroot.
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

resource "sysbox_image" "app" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-test-L1-struts2-rce.ext4"
  sha256       = "dba4252893e0b2e0ac80e5a4f6dc0d51a78051fda9858bbeb02923e892f4c88d"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_network" "lab" {
  cidr = cidrsubnet("10.240.0.0/12", 12, var.team_index)
  nat = false
  root_address = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 254)}/24"
}

resource "sysbox_node" "web" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.app.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
    allow_direct = true
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)}/24"
  }

  provisioner "file" {
    source      = "files/web/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }

  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      FLAG = "secret://input/flag"
    }
    shell = "none"
  }

  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "mvn", "-o", "jetty:run"]
    shell      = "none"
  }
}

check "struts2_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.web.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/ >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "VM Struts2 service did not become ready"
  }
}

output "web_ip" {
  value = cidrhost(cidrsubnet("10.240.0.0/12", 12, var.team_index), 10)
}
