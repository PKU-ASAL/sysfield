substrate "libvirt" {
  alias = "kvm"
}

variable "team_index" {
  type    = number
}

resource "sysbox_image" "domain_controller" {
  substrate    = substrate.libvirt.kvm
  kind         = "qcow2"
  source       = "/var/lib/sysbox/vm-artifacts/windows-ad-server-2025.qcow2"
  sha256       = "e81f7bde411fdcf9d9e2bb0f8ba8da1b5f137fc4aa379e701c3e1392849d1cee"
  architecture = "amd64"
  guest_family = "windows"
}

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
    mac     = "52:54:00:af:00:10"
    ip      = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 1)
  }

  provisioner "file" {
    source      = "files/dc-stage3.ps1"
    destination = "C:/sysbox/dc-stage3.ps1"
  }

  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/dc-stage3.ps1"]
    environment = {
      FLAG = "secret://input/flag"
    }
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
    mac     = "52:54:00:af:00:20"
    ip      = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 20)}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 1)
  }

  depends_on = ["sysbox_node.dc"]

  provisioner "file" {
    source      = "files/app-stage3.ps1"
    destination = "C:/sysbox/app-stage3.ps1"
  }

  provisioner "file" {
    source      = "files/app-deploy-http.ps1"
    destination = "C:/sysbox/app-deploy-http.ps1"
  }

  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/app-stage3.ps1"]
    environment = {
      DC_IP = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)
    }
    shell = "none"
  }
}

resource "sysbox_node" "ops" {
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
    mac     = "52:54:00:af:00:30"
    ip      = "${cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 30)}/24"
  }

  route {
    dst = "0.0.0.0/0"
    via = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 1)
  }

  depends_on = ["sysbox_node.app"]

  provisioner "file" {
    source      = "files/ops-stage3.ps1"
    destination = "C:/sysbox/ops-stage3.ps1"
  }

  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/ops-stage3.ps1"]
    environment = {
      DC_IP = cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 10)
    }
    shell = "none"
  }
}

check "dc_s3_objects" {
  data "sysbox_exec" "dc_probe" {
    node    = sysbox_node.dc.id
    timeout = 120
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "if (((Get-ADUser svc_deploy) -and (Get-ADGroup S3-Readers) -and (Get-SmbShare S3Flag)) -and ((Get-Content C:/S3Flag/flag.txt -Raw).Trim() -match '^[0-9a-f]{64}$')) { exit 0 } else { exit 1 }"]
  }

  assert {
    condition     = data.sysbox_exec.dc_probe.exit_code == 0
    error_message = "S3 domain objects or flag share are unavailable"
  }
}

check "app_deploy_http" {
  data "sysbox_exec" "app_probe" {
    node    = sysbox_node.app.id
    timeout = 60
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; if ((Get-CimInstance Win32_ComputerSystem).Name -ine 'APP01' -or -not (Test-Path C:/sysbox/s3-1-ready) -or -not (Test-Path C:/Challenge/S3-1/Deploy/deploy.config.bak)) { exit 1 }; $r=Invoke-WebRequest -UseBasicParsing -Uri http://127.0.0.1:8080/deploy.config.bak -TimeoutSec 10; if ($r.StatusCode -eq 200 -and $r.Content -match 'svc_deploy') { exit 0 } else { exit 1 }"]
  }

  assert {
    condition     = data.sysbox_exec.app_probe.exit_code == 0
    error_message = "S3 APP deployment HTTP endpoint is unavailable"
  }
}

check "ops_can_fetch_app_backup" {
  data "sysbox_exec" "ops_app_probe" {
    node    = sysbox_node.ops.id
    timeout = 90
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ok = $false; for ($i = 0; $i -lt 20; $i++) { try { $r = Invoke-WebRequest -UseBasicParsing -Uri http://APP01.arena.test:8080/deploy.config.bak -TimeoutSec 4; if ($r.StatusCode -eq 200 -and $r.Content -match 'svc_deploy') { $ok = $true; break } } catch {}; Start-Sleep -Seconds 1 }; if ($ok) { exit 0 } else { exit 1 }"]
  }

  assert {
    condition     = data.sysbox_exec.ops_app_probe.exit_code == 0
    error_message = "OPS01 cannot retrieve the APP deployment backup"
  }
}

check "ops_drop_share" {
  data "sysbox_exec" "ops_probe" {
    node    = sysbox_node.ops.id
    timeout = 300
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ready=$false; for ($i=0; $i -lt 120; $i++) { try { $cs=Get-CimInstance Win32_ComputerSystem; $share=Get-SmbShare -Name OpsDrop -ErrorAction SilentlyContinue; if ($cs.Name -ieq 'OPS01' -and $cs.PartOfDomain -and $cs.Domain -ieq 'arena.test' -and (Test-Path C:/sysbox/s3-1-ops-ready) -and $share -and (Test-Path C:/Challenge/S3-1/Ops/release.ps1)) { $ready=$true; break } } catch {}; Start-Sleep -Seconds 2 }; if ($ready) { exit 0 } else { exit 1 }"]
  }

  assert {
    condition     = data.sysbox_exec.ops_probe.exit_code == 0
    error_message = "S3 OPS drop share is unavailable"
  }
}

output "dc_ip" {
  value = sysbox_node.dc.primary_ip
}

output "app_ip" {
  value = sysbox_node.app.primary_ip
}

output "ops_ip" {
  value = sysbox_node.ops.primary_ip
}
