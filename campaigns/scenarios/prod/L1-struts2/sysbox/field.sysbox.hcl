substrate "docker" {
  alias = "local"
}

# 每个 topology generation 的独立网段：team_index 由 sysfield 持久分配
# （0..1023），赛题作者用 cidrsubnet/cidrhost 把它放进 base CIDR，类型化派生每队
# 的 /24 与节点 IP，避免字符串拼接。非敏感 input，明文直传，不走 secret。
variable "team_index" {
  type = number
}

# flag 是 canary 值：建赛时为每队派生唯一明文，apply 时经 sensitive inputs 通道
# 注入。这里不声明 variable，而是直接在 provisioner 里用 secret://input/flag
# 引用——明文只在 exec 期物化，不进 state/outputs/日志。

resource "sysbox_network" "lab" {
  cidr = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  nat  = true
}

# vulhub/struts2:2.3.30 —— S2-045 (CVE-2017-5638) RCE。镜像默认启动
# mvn jetty:run，8080 跑 Struts2 应用，无需覆盖 command 或额外初始化。
resource "sysbox_image" "app" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/struts2:2.3.30"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image     = sysbox_image.app.id
  memory    = "768"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx460m -XX:MaxMetaspaceSize=192m"
  }

  link "lab" {
    network = sysbox_network.lab.id
    # cidrhost 返回裸 IP，link.ip 需要 CIDR，故补 /24 前缀。
    ip = "${cidrhost(cidrsubnet("10.204.0.0/14", 10, var.team_index), 10)}/24"
  }

  # flaglization 装配入口：藏 flag 的「落地逻辑」在 files/web/flaglization.sh，
  # HCL 只保留「物化 secret → 调脚本」的注入通道。明文经 environment 物化为
  # $FLAG（不进命令行、不进脚本文件本身）。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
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
  provider "docker" {
    cpus = 1.00
  }
}

check "struts2_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.web.id
    # 与下方 60 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 300
    # jetty 是容器 main 进程异步启动（约 2s），provisioner/check 在容器 running
    # 后立即 exec，可能早于 jetty ready。这里轮询等它起来（最多 300s）。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "Struts2 服务未就绪"
  }
}

output "web_ip" {
  value = cidrhost(cidrsubnet("10.204.0.0/14", 10, var.team_index), 10)
}
