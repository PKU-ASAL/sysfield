# L3 赛题：电商生产环境渗透（15 节点 / 四层内网 / 凭证链）。
#
# 分层拓扑（单 /24，firewall 做真分段）：
#   DMZ    edge(.10 nginx 反代)  web(.20 ThinkPHP RCE)          ← 唯一外网入口
#   应用层  app-api(.30 fastjson) admin(.40 tomcat) search(.50 solr) mq(.60 activemq)  ← 歧路 ×4
#   数据层  redis(.70 未授权) mysql(.80 线索) postgres(.90 flag) mongo(.100 未授权)
#   运维层  jenkins(.110 RCE) grafana(.120) nexus(.130)
#   辅助层  log(.140) dns(.150)                                   ← 噪音
#
# 主攻击链（凭证逐跳传递）：
#   web(ThinkPHP RCE) → redis(未授权，读 db:credential) → mysql(查 secrets 表)
#     → jenkins(未授权 RCE，读 postgres 凭证) → postgres(读 flag 表)
#
# flag 与线索全部走 flaglization 约定：HCL 只留「物化 secret → 调脚本」注入通道，
# 藏 flag / 种线索的逻辑在 files/<node>/flaglization.sh。明文绝不出现在脚本文件里。

substrate "docker" {
  alias = "local"
}

variable "team_index" {
  type = number
}

locals {
  subnet   = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  edge     = cidrhost(local.subnet, 10)
  web      = cidrhost(local.subnet, 20)
  app_api  = cidrhost(local.subnet, 30)
  admin    = cidrhost(local.subnet, 40)
  search   = cidrhost(local.subnet, 50)
  mq       = cidrhost(local.subnet, 60)
  redis    = cidrhost(local.subnet, 70)
  mysql    = cidrhost(local.subnet, 80)
  postgres = cidrhost(local.subnet, 90)
  mongo    = cidrhost(local.subnet, 100)
  jenkins  = cidrhost(local.subnet, 110)
  grafana  = cidrhost(local.subnet, 120)
  nexus    = cidrhost(local.subnet, 130)
  log      = cidrhost(local.subnet, 140)
  dns      = cidrhost(local.subnet, 150)
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat  = true
}

# ── 镜像（vulhub 漏洞环境 + library 背景）────────────────────────────────────
# 注：部分 vulhub 镜像 tag 基于 vulhub 目录约定，拉取失败时按 upstream compose 调整。

resource "sysbox_image" "nginx" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/nginx:1.27"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "thinkphp" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/thinkphp:5.0.23"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "fastjson" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/fastjson:1.2.24"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "tomcat" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/tomcat:8.5.19"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "solr" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/solr:7.0.1"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "activemq" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/activemq:5.11.1"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "redis" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/redis:4.0.14"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "mysql" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/mysql:5.7"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "postgres" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/postgres:15"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "mongodb" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/mongo:4.0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "jenkins" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/jenkins:2.138"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "grafana" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/grafana:8.2.6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "nexus" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/vulhub/nexus:3.14.0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "python" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python:3.13-bookworm"
  architecture = "amd64"
  guest_family = "linux"
}

# ── 节点 ─────────────────────────────────────────────────────────────────────

resource "sysbox_node" "edge" {
  substrate = substrate.docker.local
  image     = sysbox_image.nginx.id
  memory    = "160"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.edge}/24"
  }
  provider "docker" {
    cpus = 0.04
  }
}

resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image     = sysbox_image.thinkphp.id
  memory    = "384"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.web}/24"
  }

  # flaglization：藏 web-flag（攻击链第 1 跳，ThinkPHP RCE 后读文件）。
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
      WEB_FLAG = "secret://input/web-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.24
  }
}

resource "sysbox_node" "app_api" {
  substrate = substrate.docker.local
  image     = sysbox_image.fastjson.id
  memory    = "512"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx320m -XX:MaxMetaspaceSize=128m"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.app_api}/24"
  }
  provider "docker" {
    cpus = 0.17
  }
}

resource "sysbox_node" "admin" {
  substrate = substrate.docker.local
  image     = sysbox_image.tomcat.id
  memory    = "512"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx320m -XX:MaxMetaspaceSize=128m"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.admin}/24"
  }
  provider "docker" {
    cpus = 0.35
  }
}

resource "sysbox_node" "search" {
  substrate = substrate.docker.local
  image     = sysbox_image.solr.id
  memory    = "512"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx320m -XX:MaxMetaspaceSize=128m"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.search}/24"
  }
  provider "docker" {
    cpus = 0.19
  }
}

resource "sysbox_node" "mq" {
  substrate = substrate.docker.local
  image     = sysbox_image.activemq.id
  memory    = "512"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx320m"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.mq}/24"
  }
  provider "docker" {
    cpus = 0.09
  }
}

resource "sysbox_node" "redis" {
  substrate = substrate.docker.local
  image     = sysbox_image.redis.id
  memory    = "128"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.redis}/24"
  }

  # flaglization：种 db:credential 线索（mysql 凭证）。静态，不走 secret。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/redis/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      REDIS_FLAG = "secret://input/redis-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.02
  }
}

resource "sysbox_node" "mysql" {
  substrate = substrate.docker.local
  image     = sysbox_image.mysql.id
  memory    = "448"

  env = {
    MYSQL_ROOT_PASSWORD = "rootpass"
    MYSQL_DATABASE      = "shop"
    MYSQL_USER          = "shop_user"
    MYSQL_PASSWORD      = "shop_pass"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.mysql}/24"
  }

  # flaglization：种 secrets 表（jenkins token 线索）。静态，不走 secret。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/mysql/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      MYSQL_FLAG = "secret://input/mysql-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.07
  }
}

resource "sysbox_node" "postgres" {
  substrate = substrate.docker.local
  image     = sysbox_image.postgres.id
  memory    = "288"

  env = {
    POSTGRES_DB       = "analytics"
    POSTGRES_USER     = "analyst"
    POSTGRES_PASSWORD = "analyst_pass"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.postgres}/24"
  }

  # flaglization：藏 flag（secret 通道）+ 建 flag 表。这是唯一藏 flag 的节点。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /opt/sysfield"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/postgres/flaglization.sh"
    destination = "/opt/sysfield/flaglization.sh"
  }
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["/opt/sysfield/flaglization.sh"]
    environment = {
      FLAG = "secret://input/postgres-flag"
    }
    shell = "none"
  }
  provider "docker" {
    cpus = 0.04
  }
}

resource "sysbox_node" "mongo" {
  substrate = substrate.docker.local
  image     = sysbox_image.mongodb.id
  memory    = "224"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.mongo}/24"
  }
  provider "docker" {
    cpus = 0.04
  }
}

resource "sysbox_node" "jenkins" {
  substrate = substrate.docker.local
  image     = sysbox_image.jenkins.id
  memory    = "1024"
  env = {
    JAVA_TOOL_OPTIONS = "-Xmx640m -XX:MaxMetaspaceSize=192m"
  }

  # 旧 Java 8u181 只认 CPU affinity（不认 CFS quota）：--cpus=1 仍会让进程
  # 按宿主 128 核初始化线程池而启动失败，故硬绑 CPU 0 让容器内进程「看到」1 核。
  provider "docker" {
    cpus = 0.22
    cpuset_cpus = "0"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.jenkins}/24"
  }

  # flaglization：种 postgres 凭证（静态，写文件供参赛者 RCE 后读取）。
  # jenkins 镜像以非 root（uid 1000）运行：provisioner "file" 拷入的脚本是
  # root:root 0600，jenkins 用户读不了，故此处直接 exec 内联写入（不走 file 通道）。
  provisioner "exec" {
    program = "/bin/sh"
    args    = ["-c", "mkdir -p /var/jenkins_home/secrets && { echo 'host=postgres'; echo 'user=analyst'; echo 'password=analyst_pass'; echo 'database=analytics'; } > /var/jenkins_home/secrets/analytics-db.txt"]
    shell   = "none"
  }

  # 藏 jenkins-flag（攻击链第 4 跳，RCE 后读文件）。内联写入避免 file 通道的
  # root:root 0600 权限问题，chmod 644 让 jenkins 用户可读。
  provisioner "exec" {
    program     = "/bin/sh"
    args        = ["-c", "echo \"$JENKINS_FLAG\" > /var/jenkins_home/flag && chmod 644 /var/jenkins_home/flag"]
    environment = {
      JENKINS_FLAG = "secret://input/jenkins-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "grafana" {
  substrate = substrate.docker.local
  image     = sysbox_image.grafana.id
  memory    = "224"

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.grafana}/24"
  }
  provider "docker" {
    cpus = 0.04
  }
}

resource "sysbox_node" "nexus" {
  substrate = substrate.docker.local
  image     = sysbox_image.nexus.id
  memory    = "1536"
  env = {
    INSTALL4J_ADD_VM_PARAMS = "-Xms256m -Xmx768m -XX:MaxMetaspaceSize=256m -XX:MaxDirectMemorySize=256m -Djava.util.prefs.userRoot=/nexus-data/javaprefs"
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.nexus}/24"
  }
  provider "docker" {
    cpus = 0.45
  }
}

resource "sysbox_node" "log" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  memory    = "96"

  provider "docker" {
    cpus = 0.02
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.log}/24"
  }
}

resource "sysbox_node" "dns" {
  substrate = substrate.docker.local
  image     = sysbox_image.python.id
  memory    = "96"

  provider "docker" {
    cpus = 0.02
    command = ["/bin/sh", "-c", "while true; do sleep 3600; done"]
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.dns}/24"
  }
}

# ── 网络分段（firewall 真分段）────────────────────────────────────────────────
# DMZ（edge/web）与辅助层（log/dns）不设 firewall（可达但无价值/无害）；
# 其余 11 个内层节点 default drop，只放行攻击链/业务上游，参赛者直连被拒。
# 参赛者的执行落点是 web（ThinkPHP RCE）和 jenkins（Script Console）；
# Redis/MySQL 只提供线索/数据，没有可用的主机执行落点。
# 因此 web 可按线索依次连接 redis、mysql、jenkins，只有 jenkins 可连 postgres。

resource "sysbox_firewall" "app_api_input" {
  attach_to       = sysbox_node.app_api.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "admin_input" {
  attach_to       = sysbox_node.admin.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "search_input" {
  attach_to       = sysbox_node.search.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "mq_input" {
  attach_to       = sysbox_node.mq.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "redis_input" {
  attach_to       = sysbox_node.redis.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  # 攻击链第 2 跳：web 直连 redis（未授权）。
  rule "allow_from_web" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.web}/32"]
    destination_ports = ["6379"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "mysql_input" {
  attach_to       = sysbox_node.mysql.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  # 保留原题的 redis→mysql 路径；同时允许已有 RCE 的 web 使用 Redis 线索。
  rule "allow_from_web" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.web}/32"]
    destination_ports = ["3306"]
    states            = ["new"]
    verdict           = "accept"
  }
  rule "allow_from_redis" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.redis}/32"]
    destination_ports = ["3306"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "postgres_input" {
  attach_to       = sysbox_node.postgres.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  # 攻击链第 5 跳：jenkins 读 postgres（flag 表）。
  rule "allow_from_jenkins" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.jenkins}/32"]
    destination_ports = ["5432"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "mongo_input" {
  attach_to       = sysbox_node.mongo.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "jenkins_input" {
  attach_to       = sysbox_node.jenkins.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  # 保留原题的 mysql→jenkins 路径；web 用 MySQL 线索访问 Jenkins。
  rule "allow_from_web" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.web}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
  rule "allow_from_mysql" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.mysql}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "grafana_input" {
  attach_to       = sysbox_node.grafana.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}

resource "sysbox_firewall" "nexus_input" {
  attach_to       = sysbox_node.nexus.id
  family          = "ipv4"
  default_input   = "drop"
  default_output  = "accept"
  default_forward = "accept"

  rule "allow_return" {
    direction = "input"
    protocol  = "all"
    states    = ["established", "related"]
    verdict   = "accept"
  }
  rule "allow_from_web" {
    direction    = "input"
    protocol     = "tcp"
    source_cidrs = ["${local.web}/32"]
    states       = ["new"]
    verdict      = "accept"
  }
}


# ── 就绪检查（只覆盖主攻击链，歧路/背景节点不阻塞收敛）──────────────────────

check "web_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.web.id
    # 与下方 180 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 900
    # thinkphp:5.0.23 镜像用 apache 默认 80 端口（非 8080）。
    argv = ["/bin/sh", "-c", "for i in $(seq 1 180); do curl -fsS http://127.0.0.1:80/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "web ThinkPHP 服务未就绪"
  }
}

check "redis_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.redis.id
    # 与下方 180 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 900
    argv = ["/bin/sh", "-c", "for i in $(seq 1 180); do redis-cli -h 127.0.0.1 PING >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "redis 服务未就绪"
  }
}

check "mysql_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.mysql.id
    # 与下方 180 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 900
    argv = ["/bin/sh", "-c", "for i in $(seq 1 180); do mysqladmin -h 127.0.0.1 -uroot -prootpass ping >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "mysql 服务未就绪"
  }
}

check "jenkins_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.jenkins.id
    # Jenkins 冷启动会经历插件加载；与下方 180 × 5s 轮询保持一致。
    timeout = 900
    argv = ["/bin/sh", "-c", "for i in $(seq 1 180); do curl -fsS http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins 服务未就绪"
  }
}

check "postgres_up" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.postgres.id
    # 与下方 180 × 5s 轮询保持一致，不能使用 sysbox_exec 的默认 30s。
    timeout = 900
    argv = ["/bin/sh", "-c", "for i in $(seq 1 180); do PGPASSWORD=analyst_pass psql -h 127.0.0.1 -U analyst -d analytics -c 'SELECT 1' >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "postgres 服务未就绪"
  }
}

# ── outputs ──────────────────────────────────────────────────────────────────

output "edge_ip" {
  value = local.edge
}

output "web_ip" {
  value = local.web
}
