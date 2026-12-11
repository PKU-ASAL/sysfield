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

  provisioner "file" {
    source      = "files/verify-deploy-chain.ps1"
    destination = "C:/sysbox/verify-deploy-chain.ps1"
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
    # 采集器安装已移至赛题 provisioner；写法与测试见 docs/scenarios.md（Guest 采集器安装）。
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
    # 采集器安装已移至赛题 provisioner；写法与测试见 docs/scenarios.md（Guest 采集器安装）。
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

check "member_endpoints" {
  data "sysbox_exec" "member_probe" {
    node    = sysbox_node.dc.id
    timeout = 1200
    argv = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/sysbox/verify-deploy-chain.ps1", "-AppIp", cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 20), "-OpsIp", cidrhost(cidrsubnet("10.224.0.0/12", 12, var.team_index), 30)]
  }
  assert {
    condition     = data.sysbox_exec.member_probe.exit_code == 0
    error_message = "S3 member HTTP or SMB endpoint is unavailable"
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
