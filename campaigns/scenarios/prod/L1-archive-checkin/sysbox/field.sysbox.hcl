substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

locals {
  subnet     = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  portal_ip  = cidrhost(local.subnet, 10)
  archive_ip = cidrhost(local.subnet, 20)
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat  = true
}

resource "sysbox_image" "portal" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/thinkphp:5.0.23"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "archive" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python:3.13-bookworm"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "portal" {
  substrate = substrate.docker.local
  image     = sysbox_image.portal.id
  memory    = "768"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/portal/flaglization.sh"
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

  provider "docker" {
    cpus = 1.00
  }
}

resource "sysbox_node" "archive" {
  substrate = substrate.docker.local
  image     = sysbox_image.archive.id
  memory    = "256"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.archive_ip}/24"
  }

  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/archive"]
    shell   = "none"
  }

  provisioner "file" {
    source      = "files/archive/archive_server.py"
    destination = "/opt/archive/archive_server.py"
  }

  provisioner "exec" {
    program    = "python3"
    args       = ["/opt/archive/archive_server.py"]
    background = true
    shell      = "none"
  }

  provider "docker" {
    cpus    = 0.25
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }
}

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://127.0.0.1:80/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal ThinkPHP 服务未就绪"
  }
}

check "archive_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.archive.id
    timeout = 300
    argv    = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS -o /dev/null http://127.0.0.1:8081/health && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "archive 教学服务未就绪"
  }
}

output "portal_ip" {
  value = local.portal_ip
}

output "archive_ip" {
  value = local.archive_ip
}
