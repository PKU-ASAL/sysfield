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
  sha256       = "e81f7bde411fdcf9d9e2bb0f8ba8da1b5f137fc4aa379e701c3e1392849d1cee"
  architecture = "amd64"
  guest_family = "windows"
}

# Pin the prebuilt member image stored in the node artifact directory.
resource "sysbox_image" "member_server" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-member-server-2025.qcow2"
  sha256       = "b164c136ff9ce29b4ec0c1ab043a1bed6d216361f2005be6726695e32bebb15f"
  architecture = "amd64"
  guest_family = "windows"
}

resource "sysbox_network" "team" {
  cidr = cidrsubnet("10.224.0.0/12", 12, var.team_index)
  nat  = false
}

resource "sysbox_node" "dc" {
  substrate = substrate.libvirt.kvm
  image     = sysbox_image.domain_controller.id
  vcpus     = 4
  memory    = "6144"

  provider "libvirt" {
    network_init = "preconfigured"
    windows_etw  = true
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
    windows_etw  = true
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
    node    = sysbox_node.app.id
    timeout = 300
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='SilentlyContinue'; for ($i=0; $i -lt 48; $i++) { $cs=Get-CimInstance Win32_ComputerSystem; $shares=Get-SmbShare; if (($cs.Name -ieq 'APP01') -and $cs.PartOfDomain -and ($cs.Domain -ieq 'arena.test') -and (Test-Path C:/sysbox/s2-1-ready) -and ($shares.Name -contains 'PublicBackup') -and ($shares.Name -contains 'AppFlag') -and ((Get-Content C:/Challenge/S2-1/AppFlag/flag.txt -Raw).Trim() -match '^[0-9a-f]{64}$')) { exit 0 }; Start-Sleep -Seconds 5 }; exit 1"]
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
