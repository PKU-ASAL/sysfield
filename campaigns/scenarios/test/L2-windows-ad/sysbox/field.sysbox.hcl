substrate "libvirt" {
  alias = "kvm"
}

variable "team_index" {
  type = number
}

resource "sysbox_image" "domain_controller" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-ad-server-2025.qcow2"
  sha256       = "1dccec6cb1f9360b48e607018f8e9db4c9ec3da981d4d31644eeabbf2f339ba5"
  architecture = "amd64"
  guest_family = "windows"
}

resource "sysbox_network" "team" {
  cidr = cidrsubnet("10.224.0.0/12", 12, var.team_index)
  nat  = false
  root_address = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 2)}/24"
}

resource "sysbox_node" "dc" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.domain_controller.id
  vcpus     = 4
  memory    = "6144"

  provider "libvirt" {
    network_init = "preconfigured"
    # 采集器安装已移至赛题 provisioner；写法与测试见 docs/scenarios.md（Guest 采集器安装）。
    vcpus        = 4
    memory       = "6144"
  }

  link "team" {
    network = sysbox_network.team.id
    mac     = "52:54:00:ad:00:10"
    ip      = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 1)
  }

  # QEMU Guest Agent writes the assignment's secret into the guest after boot.
  provisioner "exec" {
    program = "powershell.exe"
    args = [
      "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
      "-File", "C:/sysbox/set-flag.ps1"
    ]
    environment = {
      FLAG = "secret://input/flag"
    }
    shell = "none"
  }
}

check "domain_and_share" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc.id
    timeout = 60
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "if ((Get-ADUser analyst) -and (Get-ADGroup Audit-Readers) -and (Get-SmbShare Audit) -and ((Get-Content C:/Audit/flag.txt -Raw).Trim() -match '^[0-9a-f]{64}$')) { exit 0 } else { exit 1 }"
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Windows AD user, share, or assignment flag is unavailable"
  }
}

output "dc_ip" {
  value       = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)
  description = "Domain controller address inside this team's VPN range"
}
