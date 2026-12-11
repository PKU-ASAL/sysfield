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

# Pin the prebuilt member image stored in the node artifact directory.
resource "sysbox_image" "member_server" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-member-server-2025.qcow2"
  sha256       = "8b9e89182de342e30218bbc949dfc718015fda193d514d27815fa8c7511df9c1"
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

  provisioner "file" {
    source      = "files/dc-stage2.ps1"
    destination = "C:/sysbox/dc-stage2.ps1"
  }
  provisioner "file" {
    source      = "files/verify-member-pivot.ps1"
    destination = "C:/sysbox/verify-member-pivot.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/dc-stage2.ps1"]
    shell = "none"
  }
}

resource "sysbox_node" "app" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.member_server.id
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
    mac     = "52:54:00:ad:00:20"
    ip      = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 20)}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 1)
  }

  depends_on = [sysbox_node.dc.id]

  provisioner "file" {
    source      = "files/app-stage2.ps1"
    destination = "C:/sysbox/app-stage2.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/app-stage2.ps1"]
    environment = {
      DC_IP = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)
      FLAG  = "secret://input/flag"
    }
    shell = "none"
  }
}

check "dc_domain_accounts" {
  data "sysbox_exec" "dc_probe" {
    node    = sysbox_node.dc.id
    timeout = 120
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "if ((Get-ADUser svc_web) -and (Get-ADUser stage2-joiner) -and (Get-ADUser analyst)) { exit 0 } else { exit 1 }"]
  }
  assert {
    condition     = data.sysbox_exec.dc_probe.exit_code == 0
    error_message = "S2-1 domain accounts are unavailable"
  }
}

check "app_shares" {
  data "sysbox_exec" "app_probe" {
    node    = sysbox_node.dc.id
    timeout = 900
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/verify-member-pivot.ps1", "-AppIp", cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 20)]
  }
  assert {
    condition     = data.sysbox_exec.app_probe.exit_code == 0
    error_message = "S2-1 shares or flag are unavailable"
  }
}

output "dc_ip" {
  value       = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)
  description = "Domain controller address inside this team's VPN range"
}

output "app_ip" {
  value       = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 20)
  description = "APP01 address inside this team's VPN range"
}
