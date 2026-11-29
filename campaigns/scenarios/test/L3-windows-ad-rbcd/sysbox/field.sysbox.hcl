# Windows artifacts are bound to reviewed digests when this bundle is imported.
variable "team_index" {
  type = number
  default = 47
}
locals {
  subnet     = cidrsubnet("10.60.0.0/14", 10, var.team_index)
  dc_ip      = cidrhost(local.subnet, 10)
  member_ip  = cidrhost(local.subnet, 20)
  gateway_ip = cidrhost(local.subnet, 2)
}
substrate "libvirt" { alias = "local" }

# Each worker must serve these two qcow2 files over HTTP from its local artifact
# endpoint and keep them at the reviewed digest; the bundle never ships VM
# images. Sysbox portable mode rejects host absolute paths, so the source is a
# digest-pinned URL. See scripts/scenario-requirements.json for the inventory.
resource "sysbox_image" "server2025_management" {
  substrate    = substrate.libvirt.local
  kind         = "qcow2"
  source       = "http://127.0.0.1:41987/server2025-member-20261120.qcow2"
  sha256       = "fc27a6f4fca7b1631bbda5aca1383f8557f89b4b40acd4c19d927c2b3e3b1acb"
  architecture = "amd64"
  guest_family = "windows"
}

resource "sysbox_image" "server2025_ad_ds_role" {
  substrate    = substrate.libvirt.local
  kind         = "qcow2"
  source       = "http://127.0.0.1:41987/server2025-ad-ds-20261120.qcow2"
  sha256       = "3faa13fb98b9566ee05222a34550d249e7885520295a55ccb41afbd58c403a22"
  architecture = "amd64"
  guest_family = "windows"
}

resource "sysbox_network" "team" {
  cidr = local.subnet
  root_address = "${local.gateway_ip}/24"
}

resource "sysbox_node" "dc" {
  substrate = substrate.libvirt.local
  image = sysbox_image.server2025_ad_ds_role.id
  vcpus = 4
  memory = "6144"
  provider "libvirt" {
    network_init = "preconfigured"
    vcpus = 4
    memory = "6144"
  }
  link "team" {
    network = sysbox_network.team.id
    mac = "52:54:00:ad:00:10"
    ip = "${local.dc_ip}/24"
    gw = local.gateway_ip
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Force -Path C:/SysboxBuild,C:/sysbox,C:/cyberfield | Out-Null"]
    shell = "none"
  }
  provisioner "file" {
    source = "files/windows/bootstrap-generic.ps1"
    destination = "C:/SysboxBuild/bootstrap-generic.ps1"
  }
  provisioner "file" {
    source = "files/windows/finish-generic.ps1"
    destination = "C:/SysboxBuild/finish.ps1"
  }
  provisioner "file" {
    source = "files/windows/set-flag.ps1"
    destination = "C:/SysboxBuild/set-flag.ps1"
  }
  provisioner "file" {
    source = "files/windows/cyberfield-firstboot.ps1"
    destination = "C:/SysboxBuild/cyberfield-firstboot.ps1"
  }
  provisioner "file" {
    source = "files/windows/flaglization.ps1"
    destination = "C:/SysboxBuild/flaglization.ps1"
  }
  provisioner "file" {
    source = "files/windows/seed-rdcd.ps1"
    destination = "C:/SysboxBuild/seed-rdcd.ps1"
  }
  provisioner "file" {
    source = "files/windows/run-finalize-dc.ps1"
    destination = "C:/SysboxBuild/run-finalize-dc.ps1"
  }
  provisioner "file" {
    source = "files/windows/wait-rbcd-ready.ps1"
    destination = "C:/SysboxBuild/wait-rbcd-ready.ps1"
  }
  provisioner "file" {
    source = "files/windows/join-secret.ps1"
    destination = "C:/SysboxBuild/join-secret.ps1"
  }
  provisioner "file" {
    source = "files/windows/prepare-dc.ps1"
    destination = "C:/SysboxBuild/prepare-dc.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/SysboxBuild/prepare-dc.ps1", "-MemberIp", local.member_ip]
    environment = { FLAG = "secret://input/flag" }
    shell = "none"
  }
}

resource "sysbox_node" "member" {
  substrate = substrate.libvirt.local
  image = sysbox_image.server2025_management.id
  vcpus = 2
  memory = "4096"
  provider "libvirt" {
    network_init = "preconfigured"
    vcpus = 2
    memory = "4096"
  }
  link "team" {
    network = sysbox_network.team.id
    mac = "52:54:00:ad:00:20"
    ip = "${local.member_ip}/24"
    gw = local.gateway_ip
  }
  depends_on = [sysbox_node.dc.id]
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Force -Path C:/SysboxBuild,C:/sysbox,C:/cyberfield | Out-Null"]
    shell = "none"
  }
  provisioner "file" {
    source = "files/windows/join-member-runtime.ps1"
    destination = "C:/sysbox/join-member.ps1"
  }
  provisioner "file" {
    source = "files/windows/finish-member-generic.ps1"
    destination = "C:/sysbox/finish-member.ps1"
  }
  provisioner "file" {
    source = "files/windows/cyberfield-firstboot.ps1"
    destination = "C:/cyberfield/firstboot.ps1"
  }
  provisioner "file" {
    source = "files/windows/harden-member.ps1"
    destination = "C:/sysbox/harden-member.ps1"
  }
  provisioner "file" {
    source = "files/windows/join-secret.ps1"
    destination = "C:/SysboxBuild/join-secret.ps1"
  }
  provisioner "file" {
    source = "files/windows/prepare-member-join.ps1"
    destination = "C:/SysboxBuild/prepare-member-join.ps1"
  }
  provisioner "file" {
    source = "files/windows/wait-member.ps1"
    destination = "C:/SysboxBuild/wait-member.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/SysboxBuild/prepare-member-join.ps1"]
    environment = {
      AD_DC_IP = local.dc_ip
      JOIN_SEED = "secret://input/flag"
    }
    shell = "none"
  }
}

check "dc_promotion_ready" {
  data "sysbox_exec" "probe" {
    node           = sysbox_node.dc.id
    timeout        = 1200
    retry_timeout  = 3600
    retry_interval = 5
    retry_on_nonzero_exit = false
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
      "$deadline=(Get-Date).AddMinutes(20); while((Get-Date)-lt $deadline){ if(Test-Path 'C:\\sysbox\\bootstrap-error.txt'){ Write-Output 'DC bootstrap task reported failure'; exit 2 }; if(Test-Path 'C:\\sysbox\\finish-error.txt'){ Write-Output 'DC finalization task reported failure'; exit 2 }; try{ Import-Module ActiveDirectory -ErrorAction Stop; $null=Get-ADDomain -Identity 'arena.test' -ErrorAction Stop; exit 0 } catch {}; Start-Sleep -Seconds 5 }; exit 1",
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Active Directory domain promotion did not converge"
  }
}

check "member_join_wait" {
  data "sysbox_exec" "probe" {
    node           = sysbox_node.member.id
    timeout        = 3600
    retry_timeout  = 3600
    retry_interval = 5
    # This probe is read-only and safe to repeat. A Windows reboot can make
    # QGA lose the in-flight guest-exec PID; retry the probe until join/finish
    # is complete instead of turning that transient exit into a failed check.
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/SysboxBuild/wait-member.ps1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "Source member join and post-join setup did not converge"
  }
}

check "domain_ready" {
  data "sysbox_exec" "probe" {
    node           = sysbox_node.dc.id
    timeout        = 3600
    retry_timeout  = 3600
    retry_interval = 5
    retry_on_nonzero_exit = false
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/SysboxBuild/wait-rbcd-ready.ps1"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "Source AD/SPN/RC4/RBCD/MAQ configuration did not converge"
  }
}

check "domain_flag_ready" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.dc.id
    timeout = 300
    retry_timeout  = 3600
    retry_interval = 5
    retry_on_nonzero_exit = false
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$sh=Get-SmbShare -Name Flags -ErrorAction SilentlyContinue; if (-not $sh) { exit 1 }; $sa=Get-SmbShareAccess Flags; if (-not ($sa | Where-Object { $_.AccountName -eq 'ARENA\\MEMBER01$' -and $_.AccessRight -eq 'Read' })) { exit 1 }; if ($sa | Where-Object { $_.AccountName -eq 'ARENA\\Domain Computers' }) { exit 1 }; $f=Get-Content C:\\Flags\\flag.txt -Raw -ErrorAction SilentlyContinue; if (-not $f -or $f.Trim() -notmatch '^[0-9a-f]{64}$') { exit 1 }; $c=Get-ChildItem Cert:\\LocalMachine\\My | Where-Object { $_.Subject -eq 'CN=DC01.arena.test' -and $_.HasPrivateKey } | Select-Object -First 1; if (-not $c) { exit 1 }; if (-not (Get-ChildItem Cert:\\LocalMachine\\Root | Where-Object { $_.Thumbprint -eq $c.Thumbprint })) { exit 1 }; if (-not (Test-NetConnection 127.0.0.1 -Port 636 -InformationLevel Quiet)) { exit 1 }; exit 0",
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Windows AD DC is missing the flag share, its MEMBER01$ read ACL, the DC certificate, or the LDAPS listener"
  }
}

check "member_ready" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.member.id
    timeout = 300
    retry_timeout  = 3600
    retry_interval = 5
    retry_on_nonzero_exit = false
    argv = [
      "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
      "$cs=Get-CimInstance Win32_ComputerSystem; if (-not $cs.PartOfDomain -or $cs.Domain -ne 'arena.test') { exit 1 }; $l=Get-Service LanmanServer -ErrorAction SilentlyContinue; if (-not $l -or $l.Status -ne 'Running') { exit 1 }; if (-not (Get-NetTCPConnection -LocalPort 445 -State Listen -ErrorAction SilentlyContinue)) { exit 1 }; if (-not (Test-NetConnection ${local.dc_ip} -Port 445 -InformationLevel Quiet)) { exit 1 }; $mp=Get-MpComputerStatus -ErrorAction SilentlyContinue; if (-not $mp -or $mp.RealTimeProtectionEnabled -or $mp.BehaviorMonitorEnabled) { exit 1 }; exit 0",
    ]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Windows AD member is not domain-joined, or SMB 445/Defender is not in the expected state"
  }
}

output "dc_ip" {
  value = local.dc_ip
  description = "Domain controller address"
}
output "member_ip" {
  value = local.member_ip
  description = "Domain member address"
}
