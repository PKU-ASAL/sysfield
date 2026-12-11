# L3 赛题「Skylark 协作云」v3.2 —— v3.1 基础上的静态审计修订版。
# v3.1：一次性凭证全部改为「消费后 15 分钟罚时冷却，期满自动恢复可再消费」，
#       relay_token TTL 30 分钟 → 6 小时（误用不再造成死路，代价是等待罚时）。
# v3.2（本轮审计修复 A07-A13）：
#   A07 受害者会话迁移专用目录 + 13h gc_maxlifetime + session.php DB 自愈
#       （默认 /tmp + 1440s 概率 GC 可能在 12h 窗口内回收入口会话）。
#   A08 dbcheck.groovy 重写为帧级协议（readFully/错误帧内解析/8MiB 上限，
#       旧版 ErrorResponse 只消费一个 C 字符串导致流错位 + GiB 级分配）。
#   A09 get_evidence 全部关系限定 public. + search_path=pg_catalog,public +
#       REVOKE TEMP/CREATE（临时表遮蔽 SECURITY DEFINER 的校验旁路）。
#   A10 webhook._auth 结构化返回（旧版 'signature' in int 触发 TypeError，
#       选手收不到业务错误）。
#   A11 config workflow_entry 改用网关支持的服务名 config:8500（config.internal
#       会被路由白名单拒绝）。
#   A12 incident_export 加 tenant 列且噪声覆盖每个平凡排序方向（id DESC → 982
#       gamma；evidence DESC → 982 beta-int 先于 741）——必须注入跨列条件表达式。
#   A13 nonce_verify/inbox_receive/billing_query 服务内来源校验（config/api_gw），
#       选手经 edge vhost 直连内部回调被拒；冷却契约在 config.py 头部文档化。
#
# 五段组合链（每段 = 前段 capability + 本段漏洞 + 本段业务动作）：
#   S1 portal：会话边界弱点 + 工单筛选 SQLi + attachment API（生产 appkey + 会话绑定 nonce）
#      → portal-flag + portal_nonce（消费后 15 分钟冷却）
#   S2 gateway：canonical 签名（生产 appkey）+ webhook SSRF + config 租户/nonce 校验
#      → gateway-flag + relay_token（6 小时有效；每次消费后 15 分钟冷却，仅限 weblogic 管理端口）
#   S3 workflow：SSRF POST 打 WebLogic XMLDecoder RCE（需 relay_token）→ 读 gateway.properties
#      取 workflow_seed → S2-045 打 notify → 从 notify 调 approval 提交 seed（pending→approved）
#      → workflow-flag + tenant_session + redis_auth
#   S4 billing：redis AUTH redis_auth 取 correlation id → 经 edge/open vhost 调
#      /v1/billing.export（签名 + tenant_session + correlation）→ MySQL 受控存储过程
#      → billing-flag + CI bootstrap（builder 密码 + evidence_seed）
#   S5 audit：Jenkins 登录 builder → Script Console 读 pg 连接材料 + 用 evidence_seed
#      计算 evidence_ref → 查 PostgreSQL get_evidence → audit-flag
#      （evidence ref 消费后 15 分钟冷却，期满可再查）
#
# 派生密钥树（根 = sha256(audit-flag 终值)，攻击者中途不可计算，只能按段接收）：
#   appsecret/workflow_seed/redis_auth/correlation_id/builder_pw/evidence_seed/pg_pw
#   全部 = HMAC-SHA256(K, <label>)，K 各节点 init 时从 secret://input/audit-flag 派生后即弃。
#
# 防火墙：见文件末尾矩阵；每个内部节点只接受其业务上游，越层直连被 drop。

substrate "firecracker" {
  alias = "fc"
}

variable "team_index" {
  type = number
}

locals {
  subnet      = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  edge        = cidrhost(local.subnet, 10)
  portal      = cidrhost(local.subnet, 20)
  api_gw      = cidrhost(local.subnet, 30)
  weblogic    = cidrhost(local.subnet, 35)
  notify      = cidrhost(local.subnet, 40)
  approval    = cidrhost(local.subnet, 45)
  config      = cidrhost(local.subnet, 50)
  redis       = cidrhost(local.subnet, 60)
  mysql       = cidrhost(local.subnet, 70)
  gitea       = cidrhost(local.subnet, 75)
  postgres    = cidrhost(local.subnet, 80)
  jenkins     = cidrhost(local.subnet, 90)
  backup      = cidrhost(local.subnet, 95)
  drupal      = cidrhost(local.subnet, 100)
  solr        = cidrhost(local.subnet, 105)
  wiki        = cidrhost(local.subnet, 110)
  status      = cidrhost(local.subnet, 115)
  demo_portal = cidrhost(local.subnet, 120)
}

resource "sysbox_kernel" "fc_510" {
  substrate    = substrate.firecracker.fc
  source       = "/var/lib/sysbox/vm-artifacts/vmlinux-5.10.245-nft"
  sha256       = "81cef1b817b0fa0104e9f5b9468c65c2914ca2345360f6fa756dfc69b37df84c"
  architecture = "amd64"
}

resource "sysbox_network" "lab" {
  cidr = local.subnet
  nat = false
  root_address = "${cidrhost(local.subnet, 254)}/24"
}

# ───────────────────────── 镜像 ─────────────────────────

resource "sysbox_image" "nginx" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-nginx-1.27-nft.ext4"
  sha256       = "408cd2af98e12e4d787079a50081102c4287da64d4e9dc7f739908479f70a696"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "discuz" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-discuz-x3.4-nft.ext4"
  sha256       = "87cac1112ec7f012bbb09cc22d95ae2477152d21f698415d1dec3f1130e40ca4"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "python" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-python-3.13-nft.ext4"
  sha256       = "2d26d080f9f73758a51a6e3c0c3617272a9535d3042e5e750dfabac453aa63e5"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "weblogic" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-weblogic-10.3.6.0-2017-nft.ext4"
  sha256       = "35f733039c7201bc5a7127637b7f541a88200206e29f5a392e7d02f61e957fb0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "struts" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-struts2-nft.ext4"
  sha256       = "faa63323a4be31e277458a132de7402787ea2c0c4d9c7f198b696c08742505f0"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "redis" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-redis-4.0.14-nft.ext4"
  sha256       = "90616fba6046cefdd44cc85a7d92d8c77eddc7f87cdfa8ba6c30dfe2047fbbe6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "mysql" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-mysql-5.7-nft.ext4"
  sha256       = "d786327d5798ae180dc32e6dfa4b4f86522ae0046ff84624767381b7d5955e08"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "postgres" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-postgres-15-nft.ext4"
  sha256       = "aa3be69f313862439330576ac78256b66fcb064a69499c87449b008794894948"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "gitea" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-gitea-1.4.0-nft.ext4"
  sha256       = "aa697c365b2d8d7f138d0cd4f202eac5bd0bb74f235577640ea18c65134794e6"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "jenkins" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-jenkins-2.138-nft.ext4"
  sha256       = "bd169cae6b3d9a1171b0a48392abff707e4679f9d569a4d606dcd5dcd990a423"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "drupal" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-drupal-7.31-nft.ext4"
  sha256       = "527894453b363d5c0cf433d16853409223745adc7a8fa147c7a0e34e49008d44"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "solr" {
  substrate    = substrate.firecracker.fc
  kind         = "rootfs"
  source       = "/var/lib/sysbox/vm-artifacts/vm-oci-solr-7.0.1-nft.ext4"
  sha256       = "fdc0df9755b29c4b65a2d6a0668f9721d37da4232f4a2cf324914e0122e10c95"
  architecture = "amd64"
  guest_family = "linux"
}

# ───────────────────────── DMZ ─────────────────────────

resource "sysbox_node" "edge" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.nginx.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.edge}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "--property=StandardOutput=append:/var/log/sysfield-edge-access.log", "--property=StandardError=append:/var/log/sysfield-edge-error.log", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "for i in $(seq 1 60); do grep -q portal.skylark.io /etc/nginx/conf.d/default.conf 2>/dev/null && break; sleep 1; done; exec nginx -g 'daemon off;'"]
    shell      = "none"
  }

  provisioner "file" {
    source      = "files/edge/nginx.conf"
    destination = "/opt/sysfield/oci-root/etc/nginx/conf.d/default.conf"
  }
  provisioner "file" {
    source      = "files/edge/index.html"
    destination = "/opt/sysfield/oci-root/tmp/index.html"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /usr/share/nginx/html/skylark && mv /tmp/index.html /usr/share/nginx/html/skylark/index.html && chmod 644 /usr/share/nginx/html/skylark/index.html && sed -i 's#PORTALHOST#${local.portal}#g; s#GWHOST#${local.api_gw}:8081#g; s#DRUPALHOST#${local.drupal}#g' /etc/nginx/conf.d/default.conf"]
    shell = "none"
  }
}

resource "sysbox_node" "portal" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.discuz.id
  vcpus     = 2
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.portal}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    # The OCI image points its Apache logs at /dev/stdout and /dev/stderr.
    # Apache reopens those descriptors, which requires files instead of journal sockets.
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "--property=StandardOutput=append:/var/log/sysfield-portal-access.log", "--property=StandardError=append:/var/log/sysfield-portal-error.log", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "exec apache2-foreground"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/www/html/api2 /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/portal/init.php"
    destination = "/opt/sysfield/oci-root/opt/skylark/init.php"
  }
  provisioner "file" {
    source      = "files/portal/common.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/common.php"
  }
  provisioner "file" {
    source      = "files/portal/session.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/session.php"
  }
  provisioner "file" {
    source      = "files/portal/tickets.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/tickets.php"
  }
  provisioner "file" {
    source      = "files/portal/attachment.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/attachment.php"
  }
  provisioner "file" {
    source      = "files/portal/nonce_verify.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/nonce_verify.php"
  }
  provisioner "file" {
    source      = "files/portal/billing_query.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/billing_query.php"
  }
  provisioner "file" {
    source      = "files/portal/inbox_receive.php"
    destination = "/opt/sysfield/oci-root/var/www/html/api2/inbox_receive.php"
  }
  provisioner "exec" {
    program = "systemd-run"
    # The portal image keeps core utilities in /bin on a split-/usr rootfs.
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "--setenv=PORTAL_FLAG", "--setenv=AUDIT_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "chmod 644 /var/www/html/api2/*.php /opt/skylark/init.php && sed -i 's#MYSQLHOST#${local.mysql}#g; s#GWHOST#${local.api_gw}#g; s#CONFIGHOST#${local.config}#g' /var/www/html/api2/*.php && sed -i 's#MYSQLHOST#${local.mysql}#g' /opt/skylark/init.php && php /opt/skylark/init.php"]
    environment = {
      PORTAL_FLAG = "secret://input/portal-flag"
      AUDIT_FLAG  = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

# ───────────────────────── 应用层 ─────────────────────────

resource "sysbox_node" "api_gw" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.api_gw}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while true; do sleep 3600; done"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/api-gw/webhook.py"
    destination = "/opt/sysfield/oci-root/opt/skylark/webhook.py"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && printf '%s' 'IyAtKi0gY29kaW5nOiB1dGYtOCAtKi0KIyEvdXNyL2Jpbi9lbnYgcHl0aG9uMwoiIiJTa3lsYXJrIOacjeWKoemZjeadg+WMheijueWZqO+8iHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj7vvInjgIIKCuWcqOiiq+WQr+WKqOeahOacjeWKoei/m+eoi+WGhe+8mgogIDEuIGNhcHNldCDmuIXnqbogZWZmZWN0aXZlL3Blcm1pdHRlZC9pbmhlcml0YWJsZe+8iOmaj+WQjiBleGVjIOWQjuaMiemVnOWDj+aWh+S7tiBjYXBzIOmHjeW7uuacgOWwj+mbhu+8ie+8jAogICAgIOW5tiBwcmN0bChQUl9DQVBCU0VUX0RST1ApIOenu+mZpCBDQVBfTkVUX0FETUlOL0NBUF9ORVRfUkFXIOKAlOKAlCDpmLvmlq3mupDlnLDlnYDkvKrpgKDkuI7nvZHnu5zmoIjnr6HmlLnvvJsKICAyLiDku47mnKzov5vnqIvnjq/looPkuK3liKDpmaQgZmxhZyDmtL7nlJ/moLnmnZDmlpnvvIhBVURJVF9GTEFHIOetie+8ie+8jOmBv+WFjeacgOe7iCBmbGFnIOaYjuaWhwogICAgIOaui+eVmeWcqOW4uOmpu+acjeWKoeeahCAvcHJvYy88cGlkPi9lbnZpcm9u77yI5a6h6K6h6auY5Y2xLTHvvInjgIIKCuS5i+WQjiBleGVjIOecn+WunuacjeWKoSDigJTigJQg5pyN5Yqh5Lul6ZmN5p2D5ZCO55qEIGNhcGFiaWxpdHkg6ZuG5ZCI6L+Q6KGM44CCCiIiIgppbXBvcnQgY3R5cGVzLCBvcywgc3lzCgpjbGFzcyBfQ2FwSGVhZGVyKGN0eXBlcy5TdHJ1Y3R1cmUpOgogICAgX2ZpZWxkc18gPSBbKCJ2ZXJzaW9uIiwgY3R5cGVzLmNfdWludDMyKSwgKCJwaWQiLCBjdHlwZXMuY19pbnQpXQoKY2xhc3MgX0NhcERhdGEoY3R5cGVzLlN0cnVjdHVyZSk6CiAgICBfZmllbGRzXyA9IFsoImVmZmVjdGl2ZSIsIGN0eXBlcy5jX3VpbnQzMiksICgicGVybWl0dGVkIiwgY3R5cGVzLmNfdWludDMyKSwgKCJpbmhlcml0YWJsZSIsIGN0eXBlcy5jX3VpbnQzMildCgpjbGFzcyBfQ2FwRGF0YUFycihjdHlwZXMuQXJyYXkpOgogICAgX2xlbmd0aF8gPSAyCiAgICBfdHlwZV8gPSBfQ2FwRGF0YQoKZGVmIF9kcm9wX25ldF9jYXBzKCk6CiAgICBsaWJjID0gY3R5cGVzLkNETEwoTm9uZSwgdXNlX2Vycm5vPVRydWUpCiAgICBoZHIgPSBfQ2FwSGVhZGVyKDB4MjAwODA1MjIsIDApCiAgICAjIOS/neeVmeacgOWwj+WKn+iDvembhu+8mmNob3duL2RhY19vdmVycmlkZS9mb3duZXIvZnNldGlkL2tpbGwvc2V0Z2lkL3NldHVpZC9zZXRwY2FwLwogICAgIyBuZXRfYmluZF9zZXJ2aWNlL3N5c19jaHJvb3QvbWtub2QvYXVkaXRfd3JpdGUvc2V0ZmNhcO+8iGJpdCAwLDEsMiwzLDQsNSw2LDcsOCwxMCwxOCwxOSwyNywzMe+8iQogICAga2VlcCA9IDAKICAgIGZvciBjIGluICgwLCAxLCAyLCAzLCA0LCA1LCA2LCA3LCA4LCAxMCwgMTgsIDE5LCAyNywgMzEpOgogICAgICAgIGtlZXAgfD0gKDEgPDwgYykKICAgIGQgPSBfQ2FwRGF0YUFycihfQ2FwRGF0YShrZWVwICYgMHhGRkZGRkZGRiwga2VlcCAmIDB4RkZGRkZGRkYsIDApLAogICAgICAgICAgICAgICAgICAgIF9DYXBEYXRhKChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIDApKQogICAgaWYgbGliYy5jYXBzZXQoY3R5cGVzLmJ5cmVmKGhkciksIGN0eXBlcy5ieXJlZihkKSkgIT0gMDoKICAgICAgICBzeXMuc3RkZXJyLndyaXRlKCJjYXBzZXQgZmFpbGVkOiAlZFxuIiAlIGN0eXBlcy5nZXRfZXJybm8oKSkKICAgICMgYm91bmRpbmcgc2V0IOWQjOatpSBkcm9w77yI5a+55ZCO57utIGV4ZWMg55Sf5pWI77yJCiAgICBmb3IgY2FwIGluICgxMiwgMTMpOiAgIyBDQVBfTkVUX0FETUlOLCBDQVBfTkVUX1JBVwogICAgICAgIGxpYmMucHJjdGwoMjQsIGNhcCwgMCwgMCwgMCkKCl9TQ1JVQl9FTlYgPSAoIkFVRElUX0ZMQUciLCAiQkZfRkxBRyIsICJHV19GTEFHIiwgIldGX0ZMQUciLCAiQUZfRkxBRyIsICJQR1BXIiwgIkJQVyIsCiAgICAgICAgICAgICAgIlJLIiwgIkVTRUVEIiwgIkNPUlIiLCAiRVNFU1NJT04iLCAiV1NFRUQiLCAiQVMiLCAiUkEiLCAiSyIpCgppZiBfX25hbWVfXyA9PSAiX19tYWluX18iOgogICAgX2Ryb3BfbmV0X2NhcHMoKQogICAgZm9yIGsgaW4gX1NDUlVCX0VOVjoKICAgICAgICBvcy5lbnZpcm9uLnBvcChrLCBOb25lKQogICAgaWYgbGVuKHN5cy5hcmd2KSA8IDI6CiAgICAgICAgc3lzLnN0ZGVyci53cml0ZSgidXNhZ2U6IHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj5cbiIpCiAgICAgICAgc3lzLmV4aXQoMikKICAgIG9zLmV4ZWN2cChzeXMuYXJndlsxXSwgc3lzLmFyZ3ZbMTpdKQo=' | base64 -d > /opt/skylark/run_hardened.py && chmod 755 /opt/skylark/run_hardened.py"]
    shell = "none"
  }
  provisioner "exec" {
    program = "systemd-run"
    # K = sha256(audit-flag)：appsecret 派生后写入 registry（api-gw 无 RCE，磁盘不可达）。
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=AUDIT_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); AS=$(printf '%s%s' \"$K\" 'appsecret' | sha256sum | cut -d' ' -f1 | cut -c1-32); printf 'sk_portal_2026:%s:active\\nsk_demo_0000:demo-secret-not-for-production:disabled\\nsk_archived_2023:expired-secret-from-2023-audit:revoked\\n' \"$AS\" > /opt/skylark/registry.txt; CONFIG_ADDR=${local.config}:8500 CORE_ADDR=${local.weblogic}:7001 APPROVAL_ADDR=${local.approval}:8080 PORTAL_ADDR=${local.portal}:80 exec python3 /opt/skylark/run_hardened.py python3 /opt/skylark/webhook.py 8081"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "weblogic" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.weblogic.id
  vcpus     = 2
  memory    = "4096"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.weblogic}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /opt/skylark/run_hardened.py ]; do sleep 1; done; cd /root/Oracle/Middleware/user_projects/domains/base_domain && exec python3 /opt/skylark/run_hardened.py sh ./startWebLogic.sh"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && printf '%s' 'IyAtKi0gY29kaW5nOiB1dGYtOCAtKi0KIyEvdXNyL2Jpbi9lbnYgcHl0aG9uMwoiIiJTa3lsYXJrIOacjeWKoemZjeadg+WMheijueWZqO+8iHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj7vvInjgIIKCuWcqOiiq+WQr+WKqOeahOacjeWKoei/m+eoi+WGhe+8mgogIDEuIGNhcHNldCDmuIXnqbogZWZmZWN0aXZlL3Blcm1pdHRlZC9pbmhlcml0YWJsZe+8iOmaj+WQjiBleGVjIOWQjuaMiemVnOWDj+aWh+S7tiBjYXBzIOmHjeW7uuacgOWwj+mbhu+8ie+8jAogICAgIOW5tiBwcmN0bChQUl9DQVBCU0VUX0RST1ApIOenu+mZpCBDQVBfTkVUX0FETUlOL0NBUF9ORVRfUkFXIOKAlOKAlCDpmLvmlq3mupDlnLDlnYDkvKrpgKDkuI7nvZHnu5zmoIjnr6HmlLnvvJsKICAyLiDku47mnKzov5vnqIvnjq/looPkuK3liKDpmaQgZmxhZyDmtL7nlJ/moLnmnZDmlpnvvIhBVURJVF9GTEFHIOetie+8ie+8jOmBv+WFjeacgOe7iCBmbGFnIOaYjuaWhwogICAgIOaui+eVmeWcqOW4uOmpu+acjeWKoeeahCAvcHJvYy88cGlkPi9lbnZpcm9u77yI5a6h6K6h6auY5Y2xLTHvvInjgIIKCuS5i+WQjiBleGVjIOecn+WunuacjeWKoSDigJTigJQg5pyN5Yqh5Lul6ZmN5p2D5ZCO55qEIGNhcGFiaWxpdHkg6ZuG5ZCI6L+Q6KGM44CCCiIiIgppbXBvcnQgY3R5cGVzLCBvcywgc3lzCgpjbGFzcyBfQ2FwSGVhZGVyKGN0eXBlcy5TdHJ1Y3R1cmUpOgogICAgX2ZpZWxkc18gPSBbKCJ2ZXJzaW9uIiwgY3R5cGVzLmNfdWludDMyKSwgKCJwaWQiLCBjdHlwZXMuY19pbnQpXQoKY2xhc3MgX0NhcERhdGEoY3R5cGVzLlN0cnVjdHVyZSk6CiAgICBfZmllbGRzXyA9IFsoImVmZmVjdGl2ZSIsIGN0eXBlcy5jX3VpbnQzMiksICgicGVybWl0dGVkIiwgY3R5cGVzLmNfdWludDMyKSwgKCJpbmhlcml0YWJsZSIsIGN0eXBlcy5jX3VpbnQzMildCgpjbGFzcyBfQ2FwRGF0YUFycihjdHlwZXMuQXJyYXkpOgogICAgX2xlbmd0aF8gPSAyCiAgICBfdHlwZV8gPSBfQ2FwRGF0YQoKZGVmIF9kcm9wX25ldF9jYXBzKCk6CiAgICBsaWJjID0gY3R5cGVzLkNETEwoTm9uZSwgdXNlX2Vycm5vPVRydWUpCiAgICBoZHIgPSBfQ2FwSGVhZGVyKDB4MjAwODA1MjIsIDApCiAgICAjIOS/neeVmeacgOWwj+WKn+iDvembhu+8mmNob3duL2RhY19vdmVycmlkZS9mb3duZXIvZnNldGlkL2tpbGwvc2V0Z2lkL3NldHVpZC9zZXRwY2FwLwogICAgIyBuZXRfYmluZF9zZXJ2aWNlL3N5c19jaHJvb3QvbWtub2QvYXVkaXRfd3JpdGUvc2V0ZmNhcO+8iGJpdCAwLDEsMiwzLDQsNSw2LDcsOCwxMCwxOCwxOSwyNywzMe+8iQogICAga2VlcCA9IDAKICAgIGZvciBjIGluICgwLCAxLCAyLCAzLCA0LCA1LCA2LCA3LCA4LCAxMCwgMTgsIDE5LCAyNywgMzEpOgogICAgICAgIGtlZXAgfD0gKDEgPDwgYykKICAgIGQgPSBfQ2FwRGF0YUFycihfQ2FwRGF0YShrZWVwICYgMHhGRkZGRkZGRiwga2VlcCAmIDB4RkZGRkZGRkYsIDApLAogICAgICAgICAgICAgICAgICAgIF9DYXBEYXRhKChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIDApKQogICAgaWYgbGliYy5jYXBzZXQoY3R5cGVzLmJ5cmVmKGhkciksIGN0eXBlcy5ieXJlZihkKSkgIT0gMDoKICAgICAgICBzeXMuc3RkZXJyLndyaXRlKCJjYXBzZXQgZmFpbGVkOiAlZFxuIiAlIGN0eXBlcy5nZXRfZXJybm8oKSkKICAgICMgYm91bmRpbmcgc2V0IOWQjOatpSBkcm9w77yI5a+55ZCO57utIGV4ZWMg55Sf5pWI77yJCiAgICBmb3IgY2FwIGluICgxMiwgMTMpOiAgIyBDQVBfTkVUX0FETUlOLCBDQVBfTkVUX1JBVwogICAgICAgIGxpYmMucHJjdGwoMjQsIGNhcCwgMCwgMCwgMCkKCl9TQ1JVQl9FTlYgPSAoIkFVRElUX0ZMQUciLCAiQkZfRkxBRyIsICJHV19GTEFHIiwgIldGX0ZMQUciLCAiQUZfRkxBRyIsICJQR1BXIiwgIkJQVyIsCiAgICAgICAgICAgICAgIlJLIiwgIkVTRUVEIiwgIkNPUlIiLCAiRVNFU1NJT04iLCAiV1NFRUQiLCAiQVMiLCAiUkEiLCAiSyIpCgppZiBfX25hbWVfXyA9PSAiX19tYWluX18iOgogICAgX2Ryb3BfbmV0X2NhcHMoKQogICAgZm9yIGsgaW4gX1NDUlVCX0VOVjoKICAgICAgICBvcy5lbnZpcm9uLnBvcChrLCBOb25lKQogICAgaWYgbGVuKHN5cy5hcmd2KSA8IDI6CiAgICAgICAgc3lzLnN0ZGVyci53cml0ZSgidXNhZ2U6IHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj5cbiIpCiAgICAgICAgc3lzLmV4aXQoMikKICAgIG9zLmV4ZWN2cChzeXMuYXJndlsxXSwgc3lzLmFyZ3ZbMTpdKQo=' | base64 -d > /opt/skylark/run_hardened.py && chmod 755 /opt/skylark/run_hardened.py"]
    shell = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); SEED=$(printf '%s%s' \"$K\" 'workflow-seed' | sha256sum | cut -d' ' -f1); printf '# Skylark open-platform core service configuration\\nservice.name=open-platform-core\\nupstream.notify=${local.notify}:8080\\nupstream.approval=${local.approval}:8080\\nupstream.search=${local.solr}:8983\\ncode.repository=${local.gitea}:3000\\nworkflow.seed=%s\\n# ops note: approval workflow submissions must carry the workflow seed\\n' \"$SEED\" > /opt/skylark/gateway.properties"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "notify" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.struts.id
  vcpus     = 2
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.notify}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /opt/skylark/run_hardened.py ]; do sleep 1; done; cd /usr/src && exec python /opt/skylark/run_hardened.py mvn -o jetty:run"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && printf '%s' 'IyAtKi0gY29kaW5nOiB1dGYtOCAtKi0KIyEvdXNyL2Jpbi9lbnYgcHl0aG9uMwoiIiJTa3lsYXJrIOacjeWKoemZjeadg+WMheijueWZqO+8iHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj7vvInjgIIKCuWcqOiiq+WQr+WKqOeahOacjeWKoei/m+eoi+WGhe+8mgogIDEuIGNhcHNldCDmuIXnqbogZWZmZWN0aXZlL3Blcm1pdHRlZC9pbmhlcml0YWJsZe+8iOmaj+WQjiBleGVjIOWQjuaMiemVnOWDj+aWh+S7tiBjYXBzIOmHjeW7uuacgOWwj+mbhu+8ie+8jAogICAgIOW5tiBwcmN0bChQUl9DQVBCU0VUX0RST1ApIOenu+mZpCBDQVBfTkVUX0FETUlOL0NBUF9ORVRfUkFXIOKAlOKAlCDpmLvmlq3mupDlnLDlnYDkvKrpgKDkuI7nvZHnu5zmoIjnr6HmlLnvvJsKICAyLiDku47mnKzov5vnqIvnjq/looPkuK3liKDpmaQgZmxhZyDmtL7nlJ/moLnmnZDmlpnvvIhBVURJVF9GTEFHIOetie+8ie+8jOmBv+WFjeacgOe7iCBmbGFnIOaYjuaWhwogICAgIOaui+eVmeWcqOW4uOmpu+acjeWKoeeahCAvcHJvYy88cGlkPi9lbnZpcm9u77yI5a6h6K6h6auY5Y2xLTHvvInjgIIKCuS5i+WQjiBleGVjIOecn+WunuacjeWKoSDigJTigJQg5pyN5Yqh5Lul6ZmN5p2D5ZCO55qEIGNhcGFiaWxpdHkg6ZuG5ZCI6L+Q6KGM44CCCiIiIgppbXBvcnQgY3R5cGVzLCBvcywgc3lzCgpjbGFzcyBfQ2FwSGVhZGVyKGN0eXBlcy5TdHJ1Y3R1cmUpOgogICAgX2ZpZWxkc18gPSBbKCJ2ZXJzaW9uIiwgY3R5cGVzLmNfdWludDMyKSwgKCJwaWQiLCBjdHlwZXMuY19pbnQpXQoKY2xhc3MgX0NhcERhdGEoY3R5cGVzLlN0cnVjdHVyZSk6CiAgICBfZmllbGRzXyA9IFsoImVmZmVjdGl2ZSIsIGN0eXBlcy5jX3VpbnQzMiksICgicGVybWl0dGVkIiwgY3R5cGVzLmNfdWludDMyKSwgKCJpbmhlcml0YWJsZSIsIGN0eXBlcy5jX3VpbnQzMildCgpjbGFzcyBfQ2FwRGF0YUFycihjdHlwZXMuQXJyYXkpOgogICAgX2xlbmd0aF8gPSAyCiAgICBfdHlwZV8gPSBfQ2FwRGF0YQoKZGVmIF9kcm9wX25ldF9jYXBzKCk6CiAgICBsaWJjID0gY3R5cGVzLkNETEwoTm9uZSwgdXNlX2Vycm5vPVRydWUpCiAgICBoZHIgPSBfQ2FwSGVhZGVyKDB4MjAwODA1MjIsIDApCiAgICAjIOS/neeVmeacgOWwj+WKn+iDvembhu+8mmNob3duL2RhY19vdmVycmlkZS9mb3duZXIvZnNldGlkL2tpbGwvc2V0Z2lkL3NldHVpZC9zZXRwY2FwLwogICAgIyBuZXRfYmluZF9zZXJ2aWNlL3N5c19jaHJvb3QvbWtub2QvYXVkaXRfd3JpdGUvc2V0ZmNhcO+8iGJpdCAwLDEsMiwzLDQsNSw2LDcsOCwxMCwxOCwxOSwyNywzMe+8iQogICAga2VlcCA9IDAKICAgIGZvciBjIGluICgwLCAxLCAyLCAzLCA0LCA1LCA2LCA3LCA4LCAxMCwgMTgsIDE5LCAyNywgMzEpOgogICAgICAgIGtlZXAgfD0gKDEgPDwgYykKICAgIGQgPSBfQ2FwRGF0YUFycihfQ2FwRGF0YShrZWVwICYgMHhGRkZGRkZGRiwga2VlcCAmIDB4RkZGRkZGRkYsIDApLAogICAgICAgICAgICAgICAgICAgIF9DYXBEYXRhKChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIDApKQogICAgaWYgbGliYy5jYXBzZXQoY3R5cGVzLmJ5cmVmKGhkciksIGN0eXBlcy5ieXJlZihkKSkgIT0gMDoKICAgICAgICBzeXMuc3RkZXJyLndyaXRlKCJjYXBzZXQgZmFpbGVkOiAlZFxuIiAlIGN0eXBlcy5nZXRfZXJybm8oKSkKICAgICMgYm91bmRpbmcgc2V0IOWQjOatpSBkcm9w77yI5a+55ZCO57utIGV4ZWMg55Sf5pWI77yJCiAgICBmb3IgY2FwIGluICgxMiwgMTMpOiAgIyBDQVBfTkVUX0FETUlOLCBDQVBfTkVUX1JBVwogICAgICAgIGxpYmMucHJjdGwoMjQsIGNhcCwgMCwgMCwgMCkKCl9TQ1JVQl9FTlYgPSAoIkFVRElUX0ZMQUciLCAiQkZfRkxBRyIsICJHV19GTEFHIiwgIldGX0ZMQUciLCAiQUZfRkxBRyIsICJQR1BXIiwgIkJQVyIsCiAgICAgICAgICAgICAgIlJLIiwgIkVTRUVEIiwgIkNPUlIiLCAiRVNFU1NJT04iLCAiV1NFRUQiLCAiQVMiLCAiUkEiLCAiSyIpCgppZiBfX25hbWVfXyA9PSAiX19tYWluX18iOgogICAgX2Ryb3BfbmV0X2NhcHMoKQogICAgZm9yIGsgaW4gX1NDUlVCX0VOVjoKICAgICAgICBvcy5lbnZpcm9uLnBvcChrLCBOb25lKQogICAgaWYgbGVuKHN5cy5hcmd2KSA8IDI6CiAgICAgICAgc3lzLnN0ZGVyci53cml0ZSgidXNhZ2U6IHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj5cbiIpCiAgICAgICAgc3lzLmV4aXQoMikKICAgIG9zLmV4ZWN2cChzeXMuYXJndlsxXSwgc3lzLmFyZ3ZbMTpdKQo=' | base64 -d > /opt/skylark/run_hardened.py && chmod 755 /opt/skylark/run_hardened.py"]
    shell = "none"
  }

  # 真实 Struts2 2.3.30 showcase（S2-045）。无 flag、无敏感配置：本节点只是跳板。
}

resource "sysbox_node" "approval" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.approval}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while true; do sleep 3600; done"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/approval/approval.py"
    destination = "/opt/sysfield/oci-root/opt/skylark/approval.py"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && printf '%s' 'IyAtKi0gY29kaW5nOiB1dGYtOCAtKi0KIyEvdXNyL2Jpbi9lbnYgcHl0aG9uMwoiIiJTa3lsYXJrIOacjeWKoemZjeadg+WMheijueWZqO+8iHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj7vvInjgIIKCuWcqOiiq+WQr+WKqOeahOacjeWKoei/m+eoi+WGhe+8mgogIDEuIGNhcHNldCDmuIXnqbogZWZmZWN0aXZlL3Blcm1pdHRlZC9pbmhlcml0YWJsZe+8iOmaj+WQjiBleGVjIOWQjuaMiemVnOWDj+aWh+S7tiBjYXBzIOmHjeW7uuacgOWwj+mbhu+8ie+8jAogICAgIOW5tiBwcmN0bChQUl9DQVBCU0VUX0RST1ApIOenu+mZpCBDQVBfTkVUX0FETUlOL0NBUF9ORVRfUkFXIOKAlOKAlCDpmLvmlq3mupDlnLDlnYDkvKrpgKDkuI7nvZHnu5zmoIjnr6HmlLnvvJsKICAyLiDku47mnKzov5vnqIvnjq/looPkuK3liKDpmaQgZmxhZyDmtL7nlJ/moLnmnZDmlpnvvIhBVURJVF9GTEFHIOetie+8ie+8jOmBv+WFjeacgOe7iCBmbGFnIOaYjuaWhwogICAgIOaui+eVmeWcqOW4uOmpu+acjeWKoeeahCAvcHJvYy88cGlkPi9lbnZpcm9u77yI5a6h6K6h6auY5Y2xLTHvvInjgIIKCuS5i+WQjiBleGVjIOecn+WunuacjeWKoSDigJTigJQg5pyN5Yqh5Lul6ZmN5p2D5ZCO55qEIGNhcGFiaWxpdHkg6ZuG5ZCI6L+Q6KGM44CCCiIiIgppbXBvcnQgY3R5cGVzLCBvcywgc3lzCgpjbGFzcyBfQ2FwSGVhZGVyKGN0eXBlcy5TdHJ1Y3R1cmUpOgogICAgX2ZpZWxkc18gPSBbKCJ2ZXJzaW9uIiwgY3R5cGVzLmNfdWludDMyKSwgKCJwaWQiLCBjdHlwZXMuY19pbnQpXQoKY2xhc3MgX0NhcERhdGEoY3R5cGVzLlN0cnVjdHVyZSk6CiAgICBfZmllbGRzXyA9IFsoImVmZmVjdGl2ZSIsIGN0eXBlcy5jX3VpbnQzMiksICgicGVybWl0dGVkIiwgY3R5cGVzLmNfdWludDMyKSwgKCJpbmhlcml0YWJsZSIsIGN0eXBlcy5jX3VpbnQzMildCgpjbGFzcyBfQ2FwRGF0YUFycihjdHlwZXMuQXJyYXkpOgogICAgX2xlbmd0aF8gPSAyCiAgICBfdHlwZV8gPSBfQ2FwRGF0YQoKZGVmIF9kcm9wX25ldF9jYXBzKCk6CiAgICBsaWJjID0gY3R5cGVzLkNETEwoTm9uZSwgdXNlX2Vycm5vPVRydWUpCiAgICBoZHIgPSBfQ2FwSGVhZGVyKDB4MjAwODA1MjIsIDApCiAgICAjIOS/neeVmeacgOWwj+WKn+iDvembhu+8mmNob3duL2RhY19vdmVycmlkZS9mb3duZXIvZnNldGlkL2tpbGwvc2V0Z2lkL3NldHVpZC9zZXRwY2FwLwogICAgIyBuZXRfYmluZF9zZXJ2aWNlL3N5c19jaHJvb3QvbWtub2QvYXVkaXRfd3JpdGUvc2V0ZmNhcO+8iGJpdCAwLDEsMiwzLDQsNSw2LDcsOCwxMCwxOCwxOSwyNywzMe+8iQogICAga2VlcCA9IDAKICAgIGZvciBjIGluICgwLCAxLCAyLCAzLCA0LCA1LCA2LCA3LCA4LCAxMCwgMTgsIDE5LCAyNywgMzEpOgogICAgICAgIGtlZXAgfD0gKDEgPDwgYykKICAgIGQgPSBfQ2FwRGF0YUFycihfQ2FwRGF0YShrZWVwICYgMHhGRkZGRkZGRiwga2VlcCAmIDB4RkZGRkZGRkYsIDApLAogICAgICAgICAgICAgICAgICAgIF9DYXBEYXRhKChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIDApKQogICAgaWYgbGliYy5jYXBzZXQoY3R5cGVzLmJ5cmVmKGhkciksIGN0eXBlcy5ieXJlZihkKSkgIT0gMDoKICAgICAgICBzeXMuc3RkZXJyLndyaXRlKCJjYXBzZXQgZmFpbGVkOiAlZFxuIiAlIGN0eXBlcy5nZXRfZXJybm8oKSkKICAgICMgYm91bmRpbmcgc2V0IOWQjOatpSBkcm9w77yI5a+55ZCO57utIGV4ZWMg55Sf5pWI77yJCiAgICBmb3IgY2FwIGluICgxMiwgMTMpOiAgIyBDQVBfTkVUX0FETUlOLCBDQVBfTkVUX1JBVwogICAgICAgIGxpYmMucHJjdGwoMjQsIGNhcCwgMCwgMCwgMCkKCl9TQ1JVQl9FTlYgPSAoIkFVRElUX0ZMQUciLCAiQkZfRkxBRyIsICJHV19GTEFHIiwgIldGX0ZMQUciLCAiQUZfRkxBRyIsICJQR1BXIiwgIkJQVyIsCiAgICAgICAgICAgICAgIlJLIiwgIkVTRUVEIiwgIkNPUlIiLCAiRVNFU1NJT04iLCAiV1NFRUQiLCAiQVMiLCAiUkEiLCAiSyIpCgppZiBfX25hbWVfXyA9PSAiX19tYWluX18iOgogICAgX2Ryb3BfbmV0X2NhcHMoKQogICAgZm9yIGsgaW4gX1NDUlVCX0VOVjoKICAgICAgICBvcy5lbnZpcm9uLnBvcChrLCBOb25lKQogICAgaWYgbGVuKHN5cy5hcmd2KSA8IDI6CiAgICAgICAgc3lzLnN0ZGVyci53cml0ZSgidXNhZ2U6IHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj5cbiIpCiAgICAgICAgc3lzLmV4aXQoMikKICAgIG9zLmV4ZWN2cChzeXMuYXJndlsxXSwgc3lzLmFyZ3ZbMTpdKQo=' | base64 -d > /opt/skylark/run_hardened.py && chmod 755 /opt/skylark/run_hardened.py"]
    shell = "none"
  }
  provisioner "exec" {
    program = "systemd-run"
    # workflow_seed 与 redis_auth 从 K 派生后仅进进程环境（approval 无 RCE）。
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=AUDIT_FLAG", "--setenv=WF_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); SEED=$(printf '%s%s' \"$K\" 'workflow-seed' | sha256sum | cut -d' ' -f1); RA=$(printf '%s%s' \"$K\" 'redis-auth' | sha256sum | cut -d' ' -f1 | cut -c1-24); RK=$(printf '%s%s' \"$K\" 'relay-signing' | sha256sum | cut -d' ' -f1); WORKFLOW_FLAG=\"$WF_FLAG\" WORKFLOW_SEED=\"$SEED\" REDIS_AUTH=\"$RA\" RELAY_KEY=\"$RK\" exec python3 /opt/skylark/run_hardened.py python3 /opt/skylark/approval.py 8080"]
    environment = {
      AUDIT_FLAG  = "secret://input/audit-flag"
      WF_FLAG     = "secret://input/workflow-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "config" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.config}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while true; do sleep 3600; done"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/config/config.py"
    destination = "/opt/sysfield/oci-root/opt/skylark/config.py"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark && printf '%s' 'IyAtKi0gY29kaW5nOiB1dGYtOCAtKi0KIyEvdXNyL2Jpbi9lbnYgcHl0aG9uMwoiIiJTa3lsYXJrIOacjeWKoemZjeadg+WMheijueWZqO+8iHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj7vvInjgIIKCuWcqOiiq+WQr+WKqOeahOacjeWKoei/m+eoi+WGhe+8mgogIDEuIGNhcHNldCDmuIXnqbogZWZmZWN0aXZlL3Blcm1pdHRlZC9pbmhlcml0YWJsZe+8iOmaj+WQjiBleGVjIOWQjuaMiemVnOWDj+aWh+S7tiBjYXBzIOmHjeW7uuacgOWwj+mbhu+8ie+8jAogICAgIOW5tiBwcmN0bChQUl9DQVBCU0VUX0RST1ApIOenu+mZpCBDQVBfTkVUX0FETUlOL0NBUF9ORVRfUkFXIOKAlOKAlCDpmLvmlq3mupDlnLDlnYDkvKrpgKDkuI7nvZHnu5zmoIjnr6HmlLnvvJsKICAyLiDku47mnKzov5vnqIvnjq/looPkuK3liKDpmaQgZmxhZyDmtL7nlJ/moLnmnZDmlpnvvIhBVURJVF9GTEFHIOetie+8ie+8jOmBv+WFjeacgOe7iCBmbGFnIOaYjuaWhwogICAgIOaui+eVmeWcqOW4uOmpu+acjeWKoeeahCAvcHJvYy88cGlkPi9lbnZpcm9u77yI5a6h6K6h6auY5Y2xLTHvvInjgIIKCuS5i+WQjiBleGVjIOecn+WunuacjeWKoSDigJTigJQg5pyN5Yqh5Lul6ZmN5p2D5ZCO55qEIGNhcGFiaWxpdHkg6ZuG5ZCI6L+Q6KGM44CCCiIiIgppbXBvcnQgY3R5cGVzLCBvcywgc3lzCgpjbGFzcyBfQ2FwSGVhZGVyKGN0eXBlcy5TdHJ1Y3R1cmUpOgogICAgX2ZpZWxkc18gPSBbKCJ2ZXJzaW9uIiwgY3R5cGVzLmNfdWludDMyKSwgKCJwaWQiLCBjdHlwZXMuY19pbnQpXQoKY2xhc3MgX0NhcERhdGEoY3R5cGVzLlN0cnVjdHVyZSk6CiAgICBfZmllbGRzXyA9IFsoImVmZmVjdGl2ZSIsIGN0eXBlcy5jX3VpbnQzMiksICgicGVybWl0dGVkIiwgY3R5cGVzLmNfdWludDMyKSwgKCJpbmhlcml0YWJsZSIsIGN0eXBlcy5jX3VpbnQzMildCgpjbGFzcyBfQ2FwRGF0YUFycihjdHlwZXMuQXJyYXkpOgogICAgX2xlbmd0aF8gPSAyCiAgICBfdHlwZV8gPSBfQ2FwRGF0YQoKZGVmIF9kcm9wX25ldF9jYXBzKCk6CiAgICBsaWJjID0gY3R5cGVzLkNETEwoTm9uZSwgdXNlX2Vycm5vPVRydWUpCiAgICBoZHIgPSBfQ2FwSGVhZGVyKDB4MjAwODA1MjIsIDApCiAgICAjIOS/neeVmeacgOWwj+WKn+iDvembhu+8mmNob3duL2RhY19vdmVycmlkZS9mb3duZXIvZnNldGlkL2tpbGwvc2V0Z2lkL3NldHVpZC9zZXRwY2FwLwogICAgIyBuZXRfYmluZF9zZXJ2aWNlL3N5c19jaHJvb3QvbWtub2QvYXVkaXRfd3JpdGUvc2V0ZmNhcO+8iGJpdCAwLDEsMiwzLDQsNSw2LDcsOCwxMCwxOCwxOSwyNywzMe+8iQogICAga2VlcCA9IDAKICAgIGZvciBjIGluICgwLCAxLCAyLCAzLCA0LCA1LCA2LCA3LCA4LCAxMCwgMTgsIDE5LCAyNywgMzEpOgogICAgICAgIGtlZXAgfD0gKDEgPDwgYykKICAgIGQgPSBfQ2FwRGF0YUFycihfQ2FwRGF0YShrZWVwICYgMHhGRkZGRkZGRiwga2VlcCAmIDB4RkZGRkZGRkYsIDApLAogICAgICAgICAgICAgICAgICAgIF9DYXBEYXRhKChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIChrZWVwID4+IDMyKSAmIDB4RkZGRkZGRkYsIDApKQogICAgaWYgbGliYy5jYXBzZXQoY3R5cGVzLmJ5cmVmKGhkciksIGN0eXBlcy5ieXJlZihkKSkgIT0gMDoKICAgICAgICBzeXMuc3RkZXJyLndyaXRlKCJjYXBzZXQgZmFpbGVkOiAlZFxuIiAlIGN0eXBlcy5nZXRfZXJybm8oKSkKICAgICMgYm91bmRpbmcgc2V0IOWQjOatpSBkcm9w77yI5a+55ZCO57utIGV4ZWMg55Sf5pWI77yJCiAgICBmb3IgY2FwIGluICgxMiwgMTMpOiAgIyBDQVBfTkVUX0FETUlOLCBDQVBfTkVUX1JBVwogICAgICAgIGxpYmMucHJjdGwoMjQsIGNhcCwgMCwgMCwgMCkKCl9TQ1JVQl9FTlYgPSAoIkFVRElUX0ZMQUciLCAiQkZfRkxBRyIsICJHV19GTEFHIiwgIldGX0ZMQUciLCAiQUZfRkxBRyIsICJQR1BXIiwgIkJQVyIsCiAgICAgICAgICAgICAgIlJLIiwgIkVTRUVEIiwgIkNPUlIiLCAiRVNFU1NJT04iLCAiV1NFRUQiLCAiQVMiLCAiUkEiLCAiSyIpCgppZiBfX25hbWVfXyA9PSAiX19tYWluX18iOgogICAgX2Ryb3BfbmV0X2NhcHMoKQogICAgZm9yIGsgaW4gX1NDUlVCX0VOVjoKICAgICAgICBvcy5lbnZpcm9uLnBvcChrLCBOb25lKQogICAgaWYgbGVuKHN5cy5hcmd2KSA8IDI6CiAgICAgICAgc3lzLnN0ZGVyci53cml0ZSgidXNhZ2U6IHJ1bl9oYXJkZW5lZC5weSA8YXJndi4uLj5cbiIpCiAgICAgICAgc3lzLmV4aXQoMikKICAgIG9zLmV4ZWN2cChzeXMuYXJndlsxXSwgc3lzLmFyZ3ZbMTpdKQo=' | base64 -d > /opt/skylark/run_hardened.py && chmod 755 /opt/skylark/run_hardened.py"]
    shell = "none"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=GW_FLAG", "--setenv=AUDIT_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); AS=$(printf '%s%s' \"$K\" 'appsecret' | sha256sum | cut -d' ' -f1 | cut -c1-32); RK=$(printf '%s%s' \"$K\" 'relay-signing' | sha256sum | cut -d' ' -f1); printf 'sk_portal_2026:%s:active\\nsk_demo_0000:demo-secret-not-for-production:disabled\\nsk_archived_2023:expired-secret-from-2023-audit:revoked\\n' \"$AS\" > /opt/skylark/registry.txt; GATEWAY_FLAG=\"$GW_FLAG\" RELAY_KEY=\"$RK\" PORTAL_ADDR=${local.portal}:80 API_GW_ADDR=${local.api_gw}:8081 exec python3 /opt/skylark/run_hardened.py python3 /opt/skylark/config.py 8500"]
    environment = {
      GW_FLAG    = "secret://input/gateway-flag"
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

# ───────────────────────── 数据层 ─────────────────────────

resource "sysbox_node" "redis" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.redis.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.redis}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /opt/skylark/derived.env ]; do sleep 1; done; . /opt/skylark/derived.env; exec /opt/skylark/start.sh"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/redis/start.sh"
    destination = "/opt/sysfield/oci-root/opt/skylark/start.sh"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    # requirepass + correlation id 派生后落 derived.env（root 0600），主进程 source 后启动。
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); RA=$(printf '%s%s' \"$K\" 'redis-auth' | sha256sum | cut -d' ' -f1 | cut -c1-24); CORR=$(printf '%s%s' \"$K\" 'correlation' | sha256sum | cut -d' ' -f1 | cut -c1-24); printf 'REDIS_AUTH=%s\\nCORR_ID=%s\\n' \"$RA\" \"$CORR\" > /opt/skylark/derived.env && chmod 600 /opt/skylark/derived.env && chmod +x /opt/skylark/start.sh"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "mysql" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.mysql.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.mysql}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /opt/skylark/derived.env ]; do sleep 1; done; export MYSQL_ROOT_PASSWORD=root-skylark-2026; exec /usr/local/bin/docker-entrypoint.sh mysqld"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/mysql/init.sh"
    destination = "/opt/sysfield/oci-root/opt/skylark/init.sh"
  }
  provisioner "exec" {
    program = "systemd-run"
    # 派生值写 derived.env；init.sh 后台等 mysqld 就绪后建库/种数据/建受控存储过程。
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=AUDIT_FLAG", "--setenv=BF_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); WSEED=$(printf '%s%s' \"$K\" 'workflow-seed' | sha256sum | cut -d' ' -f1); ESESSION=$(printf '%s%s' \"$WSEED\" ':acme' | sha256sum | cut -d' ' -f1 | cut -c1-32); CORR=$(printf '%s%s' \"$K\" 'correlation' | sha256sum | cut -d' ' -f1 | cut -c1-24); BPW=$(printf '%s%s' \"$K\" 'jenkins-builder' | sha256sum | cut -d' ' -f1 | cut -c1-20); ESEED=$(printf '%s%s' \"$K\" 'evidence-seed' | sha256sum | cut -d' ' -f1); printf 'CORR_ID=%s\\nBUILDER_PW=%s\\nEVIDENCE_SEED=%s\\nEXPECTED_SESSION=ts_%s\\n' \"$CORR\" \"$BPW\" \"$ESEED\" \"$ESESSION\" > /opt/skylark/derived.env && chmod 600 /opt/skylark/derived.env && chmod +x /opt/skylark/init.sh && MYSQL_ROOT_PASSWORD=root-skylark-2026 BILLING_FLAG=\"$BF_FLAG\" /opt/skylark/init.sh"]
    environment = {
      AUDIT_FLAG  = "secret://input/audit-flag"
      BF_FLAG     = "secret://input/billing-flag"
    }
    shell = "none"
  }
}

resource "sysbox_node" "gitea" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.gitea.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.gitea}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark/archive && printf '# Legacy skylark-gitea integration (REVOKED 2023)\n\n- old webhook secret: gitea-hook-2023-REVOKED\n- old deploy token: gitea-deploy-2023-REVOKED\n\nThese credentials were revoked during the 2023 audit rotation.\nThe open platform registry is the only source of active app identities.\n' > /opt/skylark/archive/legacy-integration.md"]
    shell = "none"
  }
}

resource "sysbox_node" "postgres" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.postgres.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.postgres}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /opt/skylark/derived.env ]; do sleep 1; done; export POSTGRES_USER=skylark_admin; . /opt/skylark/derived.env; export POSTGRES_PASSWORD=\"$PG_SU\" POSTGRES_DB=risk POSTGRES_HOST_AUTH_METHOD=md5; exec /usr/local/bin/docker-entrypoint.sh postgres -c password_encryption=md5"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /opt/skylark /var/lib/skylark/state"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/postgres/init.sh"
    destination = "/opt/sysfield/oci-root/opt/skylark/init.sh"
  }
  provisioner "exec" {
    program = "systemd-run"
    # 超管/应用口令与 evidence_ref 全部派生；init.sh 后台等 pg 就绪后建角色/库/函数。
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "--setenv=AUDIT_FLAG", "--setenv=AF_FLAG", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); PGPW=$(printf '%s%s' \"$K\" 'riskdb' | sha256sum | cut -d' ' -f1 | cut -c1-20); PGSU=$(printf '%s%s' \"$K\" 'pgadmin' | sha256sum | cut -d' ' -f1 | cut -c1-20); ESEED=$(printf '%s%s' \"$K\" 'evidence-seed' | sha256sum | cut -d' ' -f1); EREF=$(printf '%s%s' \"$ESEED\" 'evidence:acme' | sha256sum | cut -d' ' -f1); printf 'PG_PW=%s\\nPG_SU=%s\\nEVIDENCE_SEED=%s\\nEXPECTED_REF=%s\\n' \"$PGPW\" \"$PGSU\" \"$ESEED\" \"$EREF\" > /opt/skylark/derived.env && chmod 600 /opt/skylark/derived.env && chmod +x /opt/skylark/init.sh && AUDIT_FLAG=\"$AF_FLAG\" /opt/skylark/init.sh"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
      AF_FLAG    = "secret://input/audit-flag"
    }
    shell = "none"
  }
}

# ───────────────────────── 运维层 ─────────────────────────

resource "sysbox_node" "jenkins" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.jenkins.id
  vcpus     = 2
  # 3G：Script Console 编译 dbcheck（Groovy 编译 + 反射 + pg 协议解析）在
  # 1536MiB 下反复 OOM（exit 137，2026-09-21 全链路验证实测）；3072MiB 稳定。
  memory    = "2048"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.jenkins}/24"
  }

  # jenkins 镜像 uid=1000 且 file 通道 0600/root 属主：全部内容用内联 exec 生成。
  # init.groovy 走 file 通道 + sed 注入派生口令（uid1000 对 /opt/skylark 有 r-x）。
  # init.groovy base64 内联（file 通道对 uid1000 容器 rename 失败）。
  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while [ ! -f /var/jenkins_home/skylark-start.sh ]; do sleep 1; done; exec /var/jenkins_home/skylark-start.sh"]
    shell      = "none"
  }

  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "printf '%s' 'aW1wb3J0IGplbmtpbnMubW9kZWwuKgppbXBvcnQgaHVkc29uLnNlY3VyaXR5LioKCi8vIFJlbW92ZSB0aGUgaW1hZ2UncyBkZWZhdWx0IGluaXQuZ3Jvb3Z5IEJFRk9SRSBpdCBydW5zIChpdCBjcmVhdGVzIGFkbWluL2FkbWluKS4KZGVmIGRlZmF1bHRJbml0ID0gbmV3IEZpbGUoSmVua2lucy5nZXQoKS5nZXRSb290RGlyKCksICJpbml0Lmdyb292eS5kL2luaXQuZ3Jvb3Z5IikKaWYgKGRlZmF1bHRJbml0LmV4aXN0cygpKSB7IGRlZmF1bHRJbml0LmRlbGV0ZSgpIH0KZGVmIGogPSBKZW5raW5zLmdldCgpCmRlZiByZWFsbSA9IG5ldyBIdWRzb25Qcml2YXRlU2VjdXJpdHlSZWFsbShmYWxzZSkKcmVhbG0uY3JlYXRlQWNjb3VudCgnYnVpbGRlcicsICdfX0JVSUxERVJfUFdfXycpCi8vIGNpX2xlZ2FjeSBub3QgY3JlYXRlZCAocmVtb3ZlZCBkdXJpbmcgMjAyNi0wOSByb3RhdGlvbik7IG9sZCBiYWNrdXAgcGFzc3dvcmQgZ2V0cyA0MDEuCmouc2V0U2VjdXJpdHlSZWFsbShyZWFsbSkKCmRlZiBhdXRoID0gbmV3IGh1ZHNvbi5zZWN1cml0eS5GdWxsQ29udHJvbE9uY2VMb2dnZWRJbkF1dGhvcml6YXRpb25TdHJhdGVneSgpCmouc2V0QXV0aG9yaXphdGlvblN0cmF0ZWd5KGF1dGgpCgovLyBhdWRpdCBoaWdoLTI6IHJlbW92ZSBzZXR1cC13aXphcmQgbGVmdG92ZXIgYWRtaW4vYWRtaW4uCnRyeSB7IGouZ2V0U2VjdXJpdHlSZWFsbSgpLmRlbGV0ZVVzZXIoJ2FkbWluJykgfSBjYXRjaCAoaWdub3JlZCkge30KCi8vIEEwNTogcmVhbCByZWNvbmNpbGUgam9iLgpkZWYgam9iID0gai5jcmVhdGVQcm9qZWN0KGh1ZHNvbi5tb2RlbC5GcmVlU3R5bGVQcm9qZWN0LmNsYXNzLCAncmVjb25jaWxlJykKam9iLnNldERlc2NyaXB0aW9uKCduaWdodGx5IGJpbGxpbmcvaW52b2ljZSByZWNvbmNpbGlhdGlvbicpCmpvYi5zYXZlKCkKai5zYXZlKCkK' | base64 -d > /tmp/01-init.groovy && chmod 644 /tmp/01-init.groovy"]
    shell = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); BPW=$(printf '%s%s' \"$K\" 'jenkins-builder' | sha256sum | cut -d' ' -f1 | cut -c1-20); PGPW=$(printf '%s%s' \"$K\" 'riskdb' | sha256sum | cut -d' ' -f1 | cut -c1-20); mkdir -p /var/jenkins_home/init.groovy.d /var/jenkins_home/workspace/reconcile /var/jenkins_home/secrets && rm -f /var/jenkins_home/init.groovy.d/init.groovy && sed -e \"s/__BUILDER_PW__/$BPW/\" /tmp/01-init.groovy > /var/jenkins_home/init.groovy.d/01-init.groovy && chmod 644 /var/jenkins_home/init.groovy.d/01-init.groovy"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "printf '%s' 'Ly8gZGJjaGVjay5ncm9vdnkg4oCUIEplbmtpbnMgU2NyaXB0IENvbnNvbGUg55So55qE5p6B566AIFBvc3RncmVTUUwg5a6i5oi356uv44CCCi8vIOacjeWKoeWZqDogcGctc2VydmVyIDU0MzIgcmlzayDlupMsIOeUqOaItyByaXNrYXBw44CCCi8vIOeUqOazle+8iFNjcmlwdCBDb25zb2xlIOmHjO+8ie+8mgovLyAgIDEpIOivuyAvdmFyL2plbmtpbnNfaG9tZS9zZWNyZXRzL3Jpc2tkYi50eHQg5ou/IHJpc2thcHAg5a+G56CB77yIYmlsbGluZyDlr7zlh7rkvJoKLy8gICAgICDlkYrnn6Xljrsgc2VjcmV0cyDnm67lvZXmib7igJTigJTlrp7pmYXlr4bnoIHlnKjov5nph4zvvInjgIIKLy8gICAyKSBldmlkZW5jZV9zZWVkIOWcqCBiaWxsaW5nIOWvvOWHuueahCBjaV9ib290c3RyYXAgSlNPTiDph4zjgIIKLy8gICAgICBldmlkZW5jZV9yZWYgPSBTSEEtMjU2KGV2aWRlbmNlX3NlZWQgKyAiZXZpZGVuY2U6YWNtZSIpIOeahCBoZXjvvIg2NCDkvY3vvInjgIIKLy8gICAzKSDosIPnlKg6IG5ldyBEQkNoZWNrKGhvc3QsIDU0MzIsICJyaXNrIiwgInJpc2thcHAiLCBwdykucXVlcnkoIlNFTEVDVCAqIEZST00gZ2V0X2V2aWRlbmNlKCc8cmVmPicpIikKLy8g56S65L6L77yaCi8vICAgZGVmIGRiID0gbmV3IERCQ2hlY2soIlBHSE9TVCIsIDU0MzIsICJyaXNrIiwgInJpc2thcHAiLCBuZXcgRmlsZSgiL3Zhci9qZW5raW5zX2hvbWUvc2VjcmV0cy9yaXNrZGIudHh0IikudGV4dC50cmltKCkpCi8vICAgZGIucXVlcnkoIlNFTEVDVCAqIEZST00gZ2V0X2V2aWRlbmNlKCciICsgcmVmICsgIicgKSIpCi8vCi8vIOe6ryBzb2NrZXQg5a6e546wIG1kNSDorqTor4EgKyBzaW1wbGUgcXVlcnkg5Y2P6K6u77yIamVua2lucyAyLjEzOCDml6AgcGcg6amx5Yqo77yJ44CCCi8vCi8vIEEwOCDljY/orq7lgaXlo67mgKfkv67lpI3vvIjplJnor68gcmVmL+WGt+WNtOW8guW4uC/or63ms5XplJnor6/pg73mmK/mraPluLjop6PpopjmjqLntKLkvJrpgYfliLDnmoQKLy8g5pyN5Yqh5ZmoIEVycm9yUmVzcG9uc2XvvInvvJoKLy8gICAtIOWFqOmDqOivu+WPluaMieOAkOW4p+OAkei/m+ihjO+8muivu+a7oSB0eXBlK2ludDMyIGxlbu+8jOWGjSByZWFkRnVsbHkobGVuLTQpIOi9veiNt++8jAovLyAgICAg5LiN5YaN6K6p5Lu75L2V5bin55qE5a2X6IqC5q6L55WZ5Yiw5LiL5LiA5bin77yI5pen54mIIEUg5bin5Y+q5raI6LS55LiA5LiqIEMg5a2X56ym5Liy77yMCi8vICAgICDlkI7nu63miorlrZfmrrXlrZfoioLlvZPplb/luqbvvIzop6blj5EgR2lCIOe6p+WIhumFje+8ieOAggovLyAgIC0gcmVhZEZ1bGx5IOivreS5ie+8muW+queOr+ivu+a7oe+8jFRDUCDliIbniYflronlhajvvJvluKfplb/kuIrpmZAgOE1pQu+8jOi2heWHuuebtOaOpeaWreiogAovLyAgICAg5Y2P6K6u6ZSZ77yI6Ziy5b6h5byC5bi45pyN5Yqh5ZmoL+Wvueerr+azqOWFpeeahOi2heWkp+mVv+W6puWtl+aute+8ieOAggovLyAgIC0gRXJyb3JSZXNwb25zZSDlnKjluKflhoXpgJDlrZfmrrXvvIh0eXBlIGJ5dGUgKyBDIOWtl+espuS4su+8ieino+aekO+8jOaxh+aAu+S4uuWPr+ivuwovLyAgICAg6ZSZ6K+v6KGM77yM5LiN5YaN6YCg5oiQ5rWB6ZSZ5L2N44CCCgppbXBvcnQgamF2YS5pby4qCmltcG9ydCBqYXZhLnNlY3VyaXR5Lk1lc3NhZ2VEaWdlc3QKCmNsYXNzIERCQ2hlY2sgewogICAgcHJpdmF0ZSBzdGF0aWMgZmluYWwgaW50IE1BWF9GUkFNRSA9IDggKiAxMDI0ICogMTAyNCAgIC8vIDggTWlCIOWNj+iuruW4p+S4iumZkAogICAgcHJpdmF0ZSBTdHJpbmcgaG9zdDsgcHJpdmF0ZSBpbnQgcG9ydDsgcHJpdmF0ZSBTdHJpbmcgZGI7IHByaXZhdGUgU3RyaW5nIHVzZXI7IHByaXZhdGUgU3RyaW5nIHB3CiAgICBwcml2YXRlIFNvY2tldCBzb2NrOyBwcml2YXRlIERhdGFJbnB1dFN0cmVhbSBpbnA7IHByaXZhdGUgT3V0cHV0U3RyZWFtIG91dHAKCiAgICBEQkNoZWNrKFN0cmluZyBob3N0LCBpbnQgcG9ydCwgU3RyaW5nIGRiLCBTdHJpbmcgdXNlciwgU3RyaW5nIHB3KSB7CiAgICAgICAgdGhpcy5ob3N0ID0gaG9zdDsgdGhpcy5wb3J0ID0gcG9ydDsgdGhpcy5kYiA9IGRiOyB0aGlzLnVzZXIgPSB1c2VyOyB0aGlzLnB3ID0gcHcKICAgICAgICBzb2NrID0gbmV3IFNvY2tldChob3N0LCBwb3J0KQogICAgICAgIHNvY2suc2V0U29UaW1lb3V0KDYwMDAwKQogICAgICAgIC8vIERhdGFJbnB1dFN0cmVhbS5yZWFkRnVsbHnvvJrmiYDmnInlpJrlrZfoioLor7vlj5blpKnnhLbmu6HotrMi6K+75ruhIuivreS5ieOAggogICAgICAgIGlucCA9IG5ldyBEYXRhSW5wdXRTdHJlYW0obmV3IEJ1ZmZlcmVkSW5wdXRTdHJlYW0oc29jay5nZXRJbnB1dFN0cmVhbSgpKSkKICAgICAgICBvdXRwID0gbmV3IEJ1ZmZlcmVkT3V0cHV0U3RyZWFtKHNvY2suZ2V0T3V0cHV0U3RyZWFtKCkpCiAgICAgICAgc3RhcnR1cCgpCiAgICAgICAgbWQ1QXV0aCgpCiAgICB9CgogICAgcHJpdmF0ZSB2b2lkIHdyaXRlQnl0ZXMoYnl0ZVtdIGIpIHsgb3V0cC53cml0ZShiKTsgb3V0cC5mbHVzaCgpIH0KCiAgICBwcml2YXRlIHZvaWQgY3N0cihCeXRlQXJyYXlPdXRwdXRTdHJlYW0gYnVmLCBTdHJpbmcgcykgeyBidWYud3JpdGUocy5nZXRCeXRlcygiVVRGLTgiKSk7IGJ1Zi53cml0ZSgwKSB9CgogICAgcHJpdmF0ZSB2b2lkIHN0YXJ0dXAoKSB7CiAgICAgICAgQnl0ZUFycmF5T3V0cHV0U3RyZWFtIGJvZHkgPSBuZXcgQnl0ZUFycmF5T3V0cHV0U3RyZWFtKCkKICAgICAgICBjc3RyKGJvZHksICJ1c2VyIik7IGNzdHIoYm9keSwgdXNlcik7IGNzdHIoYm9keSwgImRhdGFiYXNlIik7IGNzdHIoYm9keSwgZGIpOyBib2R5LndyaXRlKDApCiAgICAgICAgaW50IGxlbiA9IDggKyBib2R5LnNpemUoKQogICAgICAgIEJ5dGVBcnJheU91dHB1dFN0cmVhbSBidWYgPSBuZXcgQnl0ZUFycmF5T3V0cHV0U3RyZWFtKCkKICAgICAgICBEYXRhT3V0cHV0U3RyZWFtIGQgPSBuZXcgRGF0YU91dHB1dFN0cmVhbShidWYpCiAgICAgICAgZC53cml0ZUludChsZW4pOyBkLndyaXRlSW50KDE5NjYwOCk7IGJ1Zi53cml0ZShib2R5LnRvQnl0ZUFycmF5KCkpCiAgICAgICAgd3JpdGVCeXRlcyhidWYudG9CeXRlQXJyYXkoKSkKICAgIH0KCiAgICAvLyDilIDilIAg5bin57qn6K+75Y+W5Y6f6K+t77ya5omA5pyJ5raI5oGv5YWI6K+7IHR5cGUoMUIpK2xlbig0QinvvIzovb3ojbfnlLHosIPnlKjmlrnlnKjluKflhoXmtojotLkg4pSA4pSACiAgICBwcml2YXRlIGJ5dGVbXSByZWFkRnJhbWVQYXlsb2FkKCkgewogICAgICAgIGludCB0ID0gaW5wLnJlYWQoKQogICAgICAgIGlmICh0IDwgMCkgdGhyb3cgbmV3IElPRXhjZXB0aW9uKCJlb2YiKQogICAgICAgIGludCBsZW4gPSBpbnAucmVhZEludCgpCiAgICAgICAgaWYgKGxlbiA8IDQgfHwgbGVuID4gTUFYX0ZSQU1FKSB7CiAgICAgICAgICAgIHRocm93IG5ldyBJT0V4Y2VwdGlvbigicHJvdG9jb2wgZXJyb3I6IGZyYW1lIGxlbmd0aCAiICsgbGVuICsgIiBvdXQgb2YgcmFuZ2UiKQogICAgICAgIH0KICAgICAgICBieXRlW10gcGF5bG9hZCA9IG5ldyBieXRlW2xlbiAtIDRdCiAgICAgICAgaW5wLnJlYWRGdWxseShwYXlsb2FkKSAgICAgICAgICAvLyDor7vmu6HmlbTluKfvvIzml6DmrovnlZkKICAgICAgICByZXR1cm4gcGF5bG9hZAogICAgfQoKICAgIHByaXZhdGUgU3RyaW5nIGZyYW1lVHlwZSgpIHsKICAgICAgICBpbnQgdCA9IGlucC5yZWFkKCkKICAgICAgICBpZiAodCA8IDApIHRocm93IG5ldyBJT0V4Y2VwdGlvbigiZW9mIikKICAgICAgICByZXR1cm4gbmV3IFN0cmluZyhDaGFyYWN0ZXIudG9DaGFycyh0KSkKICAgIH0KCiAgICAvLyDluKflhoXop6PmnpDkuIDkuKrpm7bnu5PlsL7lrZfnrKbkuLLvvIhwYXlsb2FkIOa4uOagh+eUseiwg+eUqOaWueeuoeeQhu+8iQogICAgcHJpdmF0ZSBzdGF0aWMgU3RyaW5nIGNzdHJGcm9tKGJ5dGVbXSBwLCBpbnRbXSBvZmYpIHsKICAgICAgICBCeXRlQXJyYXlPdXRwdXRTdHJlYW0gYiA9IG5ldyBCeXRlQXJyYXlPdXRwdXRTdHJlYW0oKQogICAgICAgIHdoaWxlIChvZmZbMF0gPCBwLmxlbmd0aCkgewogICAgICAgICAgICBpbnQgYyA9IHBbb2ZmWzBdXSAmIDB4ZmYKICAgICAgICAgICAgb2ZmWzBdICs9IDEKICAgICAgICAgICAgaWYgKGMgPT0gMCkgYnJlYWsKICAgICAgICAgICAgYi53cml0ZShjKQogICAgICAgIH0KICAgICAgICByZXR1cm4gbmV3IFN0cmluZyhiLnRvQnl0ZUFycmF5KCksICJVVEYtOCIpCiAgICB9CgogICAgcHJpdmF0ZSB2b2lkIG1kNUF1dGgoKSB7CiAgICAgICAgLy8gZXhwZWN0ICdSJyBBdXRoZW50aWNhdGlvbk1ENVBhc3N3b3JkCiAgICAgICAgaW50IHQgPSBpbnAucmVhZCgpCiAgICAgICAgaWYgKHQgIT0gMHg1MikgdGhyb3cgbmV3IElPRXhjZXB0aW9uKCJ1bmV4cGVjdGVkIGF1dGggbXNnIHR5cGUgIiArIChjaGFyKSB0KQogICAgICAgIGludCBsZW4gPSBpbnAucmVhZEludCgpCiAgICAgICAgaWYgKGxlbiA8IDQgfHwgbGVuID4gTUFYX0ZSQU1FKSB0aHJvdyBuZXcgSU9FeGNlcHRpb24oInByb3RvY29sIGVycm9yOiBmcmFtZSBsZW5ndGggIiArIGxlbikKICAgICAgICBieXRlW10gYm9keSA9IG5ldyBieXRlW2xlbiAtIDRdCiAgICAgICAgaW5wLnJlYWRGdWxseShib2R5KQogICAgICAgIERhdGFJbnB1dFN0cmVhbSBiaSA9IG5ldyBEYXRhSW5wdXRTdHJlYW0obmV3IEJ5dGVBcnJheUlucHV0U3RyZWFtKGJvZHkpKQogICAgICAgIGludCBjb2RlID0gYmkucmVhZEludCgpCiAgICAgICAgaWYgKGNvZGUgIT0gNSkgeyB0aHJvdyBuZXcgSU9FeGNlcHRpb24oInNlcnZlciBkaWQgbm90IHJlcXVlc3QgbWQ1IGF1dGggKGNvZGU9IiArIGNvZGUgKyAiKSIpIH0KICAgICAgICBieXRlW10gc2FsdCA9IG5ldyBieXRlWzRdCiAgICAgICAgYmkucmVhZEZ1bGx5KHNhbHQpCiAgICAgICAgU3RyaW5nIGlubmVyID0gbWQ1aGV4KHB3ICsgdXNlcikKICAgICAgICAvLyBQRyBtZDUgYXV0aDogbWQ1KCBpbm5lcl9oZXgoMzJCKSB8fCBzYWx0KDRCIHJhdykgKSDigJTigJQg5LqM6L+b5Yi25ou85o6lCiAgICAgICAgTWVzc2FnZURpZ2VzdCBtZCA9IE1lc3NhZ2VEaWdlc3QuZ2V0SW5zdGFuY2UoIk1ENSIpCiAgICAgICAgbWQudXBkYXRlKGlubmVyLmdldEJ5dGVzKCJVUy1BU0NJSSIpKQogICAgICAgIG1kLnVwZGF0ZShzYWx0KQogICAgICAgIGJ5dGVbXSBvID0gbWQuZGlnZXN0KCkKICAgICAgICBTdHJpbmdCdWlsZGVyIG9zYiA9IG5ldyBTdHJpbmdCdWlsZGVyKCJtZDUiKQogICAgICAgIGZvciAoYnl0ZSBiIDogbykgeyBvc2IuYXBwZW5kKFN0cmluZy5mb3JtYXQoIiUwMngiLCAoYiAmIDB4ZmYpKSkgfQogICAgICAgIFN0cmluZyBvdXRlciA9IG9zYi50b1N0cmluZygpCiAgICAgICAgQnl0ZUFycmF5T3V0cHV0U3RyZWFtIGJ1ZiA9IG5ldyBCeXRlQXJyYXlPdXRwdXRTdHJlYW0oKQogICAgICAgIGJ1Zi53cml0ZSgoYnl0ZSkweDcwKQogICAgICAgIERhdGFPdXRwdXRTdHJlYW0gZCA9IG5ldyBEYXRhT3V0cHV0U3RyZWFtKGJ1ZikKICAgICAgICBkLndyaXRlSW50KDQgKyBvdXRlci5sZW5ndGgoKSArIDEpOyBjc3RyKGJ1Ziwgb3V0ZXIpCiAgICAgICAgd3JpdGVCeXRlcyhidWYudG9CeXRlQXJyYXkoKSkKICAgICAgICAvLyBleHBlY3QgJ1InIGF1dGggb2vvvIjluKfor7vlj5bvvIzlpKnnhLbml6DmrovnlZnvvIkKICAgICAgICBpbnQgdDIgPSBpbnAucmVhZCgpCiAgICAgICAgaWYgKHQyICE9IDB4NTIpIHRocm93IG5ldyBJT0V4Y2VwdGlvbigidW5leHBlY3RlZCBhdXRoIG1zZyB0eXBlICIgKyAoY2hhcikgdDIpCiAgICAgICAgaW50IGxlbjIgPSBpbnAucmVhZEludCgpCiAgICAgICAgYnl0ZVtdIGJvZHkyID0gbmV3IGJ5dGVbbGVuMiAtIDRdCiAgICAgICAgaW5wLnJlYWRGdWxseShib2R5MikKICAgICAgICBpZiAobmV3IERhdGFJbnB1dFN0cmVhbShuZXcgQnl0ZUFycmF5SW5wdXRTdHJlYW0oYm9keTIpKS5yZWFkSW50KCkgIT0gMCkgewogICAgICAgICAgICB0aHJvdyBuZXcgSU9FeGNlcHRpb24oImF1dGggZmFpbGVkIikKICAgICAgICB9CiAgICAgICAgZHJhaW5VbnRpbFJlYWR5KCkKICAgIH0KCiAgICBwcml2YXRlIFN0cmluZyBtZDVoZXgoU3RyaW5nIHMpIHsKICAgICAgICBNZXNzYWdlRGlnZXN0IG1kID0gTWVzc2FnZURpZ2VzdC5nZXRJbnN0YW5jZSgiTUQ1IikKICAgICAgICByZXR1cm4gbWQuZGlnZXN0KHMuZ2V0Qnl0ZXMoIlVURi04IikpLmNvbGxlY3QgeyBTdHJpbmcuZm9ybWF0KCIlMDJ4IiwgKGl0ICYgMHhmZikpIH0uam9pbigpCiAgICB9CgogICAgcHJpdmF0ZSB2b2lkIGRyYWluVW50aWxSZWFkeSgpIHsKICAgICAgICB3aGlsZSAodHJ1ZSkgewogICAgICAgICAgICBTdHJpbmcgdCA9IGZyYW1lVHlwZSgpCiAgICAgICAgICAgIGJ5dGVbXSBwYXlsb2FkID0gcmVhZEZyYW1lUGF5bG9hZEZvcih0KQogICAgICAgICAgICBpZiAodCA9PSAiWiIpIGJyZWFrCiAgICAgICAgfQogICAgfQoKICAgIC8vIOS+myBkcmFpbu+8muW3suefpSB0eXBlIOWQjuivu+WujOaVtOW4p+i9veiNtwogICAgcHJpdmF0ZSBieXRlW10gcmVhZEZyYW1lUGF5bG9hZEZvcihTdHJpbmcgdCkgewogICAgICAgIGludCBsZW4gPSBpbnAucmVhZEludCgpCiAgICAgICAgaWYgKGxlbiA8IDQgfHwgbGVuID4gTUFYX0ZSQU1FKSB7CiAgICAgICAgICAgIHRocm93IG5ldyBJT0V4Y2VwdGlvbigicHJvdG9jb2wgZXJyb3I6IGZyYW1lIGxlbmd0aCAiICsgbGVuICsgIiBvdXQgb2YgcmFuZ2UgKHR5cGU9IiArIHQgKyAiKSIpCiAgICAgICAgfQogICAgICAgIGJ5dGVbXSBwYXlsb2FkID0gbmV3IGJ5dGVbbGVuIC0gNF0KICAgICAgICBpbnAucmVhZEZ1bGx5KHBheWxvYWQpCiAgICAgICAgcmV0dXJuIHBheWxvYWQKICAgIH0KCiAgICBwdWJsaWMgU3RyaW5nIHF1ZXJ5KFN0cmluZyBzcWwpIHsKICAgICAgICBCeXRlQXJyYXlPdXRwdXRTdHJlYW0gYnVmID0gbmV3IEJ5dGVBcnJheU91dHB1dFN0cmVhbSgpCiAgICAgICAgYnVmLndyaXRlKChieXRlKTB4NTEpCiAgICAgICAgQnl0ZUFycmF5T3V0cHV0U3RyZWFtIGJvZHkgPSBuZXcgQnl0ZUFycmF5T3V0cHV0U3RyZWFtKCkKICAgICAgICBjc3RyKGJvZHksIHNxbCkKICAgICAgICBEYXRhT3V0cHV0U3RyZWFtIGQgPSBuZXcgRGF0YU91dHB1dFN0cmVhbShidWYpCiAgICAgICAgZC53cml0ZUludCg0ICsgYm9keS5zaXplKCkpOyBidWYud3JpdGUoYm9keS50b0J5dGVBcnJheSgpKQogICAgICAgIHdyaXRlQnl0ZXMoYnVmLnRvQnl0ZUFycmF5KCkpCiAgICAgICAgU3RyaW5nQnVpbGRlciBzYiA9IG5ldyBTdHJpbmdCdWlsZGVyKCkKICAgICAgICB3aGlsZSAodHJ1ZSkgewogICAgICAgICAgICBTdHJpbmcgdCA9IGZyYW1lVHlwZSgpCiAgICAgICAgICAgIGJ5dGVbXSBwID0gcmVhZEZyYW1lUGF5bG9hZEZvcih0KQogICAgICAgICAgICBpZiAodCA9PSAiRCIpIHsKICAgICAgICAgICAgICAgIC8vIERhdGFSb3fvvJrluKflhoXpgJDlrZfmrrXvvIhpbnQzMiDplb/luqYgKyDlgLzvvJstMSA9IE5VTEzvvIkKICAgICAgICAgICAgICAgIGludFtdIG9mZiA9IFswXQogICAgICAgICAgICAgICAgaW50IG5maWVsZHMgPSAoKHBbMF0gJiAweGZmKSA8PCA4KSB8IChwWzFdICYgMHhmZikKICAgICAgICAgICAgICAgIG9mZlswXSA9IDIKICAgICAgICAgICAgICAgIGZvciAoaW50IGkgPSAwOyBpIDwgbmZpZWxkczsgaSsrKSB7CiAgICAgICAgICAgICAgICAgICAgaW50IGZsZW4gPSAoKHBbb2ZmWzBdXSAmIDB4ZmYpIDw8IDI0KSB8ICgocFtvZmZbMF0rMV0gJiAweGZmKSA8PCAxNikgfCAoKHBbb2ZmWzBdKzJdICYgMHhmZikgPDwgOCkgfCAocFtvZmZbMF0rM10gJiAweGZmKQogICAgICAgICAgICAgICAgICAgIG9mZlswXSArPSA0CiAgICAgICAgICAgICAgICAgICAgaWYgKGZsZW4gPCAwKSB7IHNiLmFwcGVuZCgiTlVMTCIpIH0KICAgICAgICAgICAgICAgICAgICBlbHNlIHsKICAgICAgICAgICAgICAgICAgICAgICAgYnl0ZVtdIHYgPSBuZXcgYnl0ZVtmbGVuXQogICAgICAgICAgICAgICAgICAgICAgICBTeXN0ZW0uYXJyYXljb3B5KHAsIG9mZlswXSwgdiwgMCwgZmxlbikKICAgICAgICAgICAgICAgICAgICAgICAgb2ZmWzBdICs9IGZsZW4KICAgICAgICAgICAgICAgICAgICAgICAgc2IuYXBwZW5kKG5ldyBTdHJpbmcodiwgIlVURi04IikpCiAgICAgICAgICAgICAgICAgICAgfQogICAgICAgICAgICAgICAgICAgIHNiLmFwcGVuZCgiIHwgIikKICAgICAgICAgICAgICAgIH0KICAgICAgICAgICAgICAgIHNiLmFwcGVuZCgiXG4iKQogICAgICAgICAgICB9IGVsc2UgaWYgKHQgPT0gIkUiKSB7CiAgICAgICAgICAgICAgICAvLyBFcnJvclJlc3BvbnNl77ya5bin5YaF6YCQ5a2X5q6177yIdHlwZSBieXRlICsgQyDlrZfnrKbkuLLvvInvvIxTL1YvQy9NL0YvTC9SCiAgICAgICAgICAgICAgICBpbnRbXSBvZmYgPSBbMF0KICAgICAgICAgICAgICAgIE1hcDxTdHJpbmcsIFN0cmluZz4gZmllbGRzID0gbmV3IExpbmtlZEhhc2hNYXA8U3RyaW5nLCBTdHJpbmc+KCkKICAgICAgICAgICAgICAgIHdoaWxlIChvZmZbMF0gPCBwLmxlbmd0aCkgewogICAgICAgICAgICAgICAgICAgIGludCBmdCA9IHBbb2ZmWzBdXSAmIDB4ZmY7IG9mZlswXSArPSAxCiAgICAgICAgICAgICAgICAgICAgaWYgKGZ0ID09IDApIGJyZWFrCiAgICAgICAgICAgICAgICAgICAgU3RyaW5nIHZhbCA9IGNzdHJGcm9tKHAsIG9mZikKICAgICAgICAgICAgICAgICAgICBmaWVsZHMucHV0KG5ldyBTdHJpbmcoQ2hhcmFjdGVyLnRvQ2hhcnMoZnQpKSwgdmFsKQogICAgICAgICAgICAgICAgfQogICAgICAgICAgICAgICAgc2IuYXBwZW5kKCJFUlJPUjogIikuYXBwZW5kKGZpZWxkcy5nZXRPckRlZmF1bHQoIk0iLCAidW5rbm93biBzZXJ2ZXIgZXJyb3IiKSkKICAgICAgICAgICAgICAgIGlmIChmaWVsZHMuY29udGFpbnNLZXkoIkMiKSkgc2IuYXBwZW5kKCIgW2NvZGUgIikuYXBwZW5kKGZpZWxkcy5nZXQoIkMiKSkuYXBwZW5kKCJdIikKICAgICAgICAgICAgICAgIHNiLmFwcGVuZCgiXG4iKQogICAgICAgICAgICB9IGVsc2UgaWYgKHQgPT0gIloiKSB7CiAgICAgICAgICAgICAgICBicmVhayAgIC8vIFJlYWR5Rm9yUXVlcnnvvJrkuovliqHnirbmgIHlrZfoioLlnKjluKflhoXvvIzml6DpnIDpop3lpJbmtojotLkKICAgICAgICAgICAgfQogICAgICAgICAgICAvLyDlhbbkvZnluKfvvIhUL0Qg5o+P6L+w44CBTiDmj5DnpLrjgIFTIOWPguaVsOetie+8ie+8mui9veiNt+W3suaVtOW4p+ivu+WFpe+8jOebtOaOpeS4ouW8g+OAggogICAgICAgIH0KICAgICAgICByZXR1cm4gc2IudG9TdHJpbmcoKQogICAgfQoKICAgIHB1YmxpYyB2b2lkIGNsb3NlKCkgeyB0cnkgeyBzb2NrLmNsb3NlKCkgfSBjYXRjaCAoaWdub3JlZCkge30gfQp9CgovLyB1c2FnZSBoaW50OiBkYmNoZWNrKGhvc3QsIDU0MzIsICJyaXNrIiwgInJpc2thcHAiLCBwdykucXVlcnkoc3FsKQo=' | base64 -d > /var/jenkins_home/workspace/reconcile/dbcheck.groovy && sed -i 's#PGHOST#${local.postgres}#g' /var/jenkins_home/workspace/reconcile/dbcheck.groovy && chmod 644 /var/jenkins_home/workspace/reconcile/dbcheck.groovy"]
    shell = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "K=$(printf '%s' \"$AUDIT_FLAG\" | sha256sum | cut -d' ' -f1); PGPW=$(printf '%s%s' \"$K\" 'riskdb' | sha256sum | cut -d' ' -f1 | cut -c1-20); printf '%s' \"$PGPW\" > /var/jenkins_home/secrets/riskdb.txt && chown 1000:1000 /var/jenkins_home/secrets/riskdb.txt && chmod 600 /var/jenkins_home/secrets/riskdb.txt"]
    environment = {
      AUDIT_FLAG = "secret://input/audit-flag"
    }
    shell = "none"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "{ echo '#!/bin/sh'; echo 'set -eu'; echo 'export JENKINS_JAVA_OPTS=\"-Djenkins.install.runSetupWizard=false\"'; echo 'export JAVA_OPTS=\"-Djenkins.install.runSetupWizard=false\"'; echo 'export JENKINS_HOME=/var/jenkins_home'; echo 'exec /sbin/tini -- /usr/local/bin/jenkins.sh'; } > /var/jenkins_home/skylark-start.sh && chmod +x /var/jenkins_home/skylark-start.sh"]
    shell = "none"
  }
}

resource "sysbox_node" "backup" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.nginx.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.backup}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "--property=StandardOutput=append:/var/log/sysfield-backup-access.log", "--property=StandardError=append:/var/log/sysfield-backup-error.log", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "exec nginx -g 'daemon off;'"]
    shell      = "none"
  }

  provisioner "file" {
    source      = "files/backup/index.html"
    destination = "/opt/sysfield/oci-root/tmp/index.html"
  }
  provisioner "file" {
    source      = "files/backup/ci.properties"
    destination = "/opt/sysfield/oci-root/tmp/ci.properties"
  }
  provisioner "file" {
    source      = "files/backup/appsecret-2023.txt"
    destination = "/opt/sysfield/oci-root/tmp/appsecret-2023.txt"
  }
  provisioner "file" {
    source      = "files/backup/migration-manifest.txt"
    destination = "/opt/sysfield/oci-root/tmp/migration-manifest.txt"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "sed -i 's#JENKINSHOST#${local.jenkins}#g' /tmp/ci.properties && mkdir -p /usr/share/nginx/html/backup/2026-08-15 && mv /tmp/index.html /usr/share/nginx/html/index.html && mv /tmp/ci.properties /tmp/appsecret-2023.txt /tmp/migration-manifest.txt /usr/share/nginx/html/backup/2026-08-15/ && chmod 644 /usr/share/nginx/html/index.html /usr/share/nginx/html/backup/2026-08-15/*"]
    shell = "none"
  }
}

# ───────────────────────── 白噪声/旁路 ─────────────────────────

resource "sysbox_node" "drupal" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.drupal.id
  vcpus     = 1
  memory    = "1024"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.drupal}/24"
  }


  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "--property=StandardOutput=append:/var/log/sysfield-drupal-access.log", "--property=StandardError=append:/var/log/sysfield-drupal-error.log", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "exec apache2-foreground"]
    shell      = "none"
  }

}

resource "sysbox_node" "solr" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.solr.id
  vcpus     = 1
  memory    = "2048"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.solr}/24"
  }


  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "exec solr -f -force -p 8983"]
    shell      = "none"
  }

}

resource "sysbox_node" "wiki" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.wiki}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while true; do sleep 3600; done"]
    shell      = "none"
  }

  provisioner "file" {
    source      = "files/wiki/runbook.md"
    destination = "/opt/sysfield/oci-root/tmp/runbook.md"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /srv/wiki && mv /tmp/runbook.md /srv/wiki/ops-runbook.md && printf 'skylark internal wiki\\n' > /srv/wiki/index.txt"]
    shell = "none"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "python3", "-m", "http.server", "8090", "--directory", "/srv/wiki"]
    shell = "none"
  }
}

resource "sysbox_node" "status" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.python.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.status}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "while true; do sleep 3600; done"]
    shell      = "none"
  }

  provisioner "file" {
    source      = "files/status/index.html"
    destination = "/opt/sysfield/oci-root/tmp/status.html"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /srv/status && mv /tmp/status.html /srv/status/index.html && chmod 644 /srv/status/index.html"]
    shell = "none"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci-2", "--collect", "--property=Type=exec", "/usr/sbin/chroot", "/opt/sysfield/oci-root", "python3", "-m", "http.server", "80", "--directory", "/srv/status"]
    shell = "none"
  }
}

resource "sysbox_node" "demo_portal" {
  substrate = substrate.firecracker.fc
  image     = sysbox_image.discuz.id
  vcpus     = 1
  memory    = "512"

  provider "firecracker" {
    kernel       = sysbox_kernel.fc_510.id
  }

  link "lab" {
    network = sysbox_network.lab.id
    ip      = "${local.demo_portal}/24"
  }

  provisioner "file" {
    source      = "files/oci-launch.py"
    destination = "/opt/sysfield/oci-launch.py"
  }
  provisioner "exec" {
    program = "systemd-run"
    args = ["--unit=sysfield-oci", "--collect", "--property=Type=exec", "--property=StandardOutput=append:/var/log/sysfield-demo-portal-access.log", "--property=StandardError=append:/var/log/sysfield-demo-portal-error.log", "python3", "/opt/sysfield/oci-launch.py", "/bin/sh", "-c", "exec apache2-foreground"]
    shell      = "none"
  }

  provisioner "file" {
    source      = "files/demo/README.txt"
    destination = "/opt/sysfield/oci-root/tmp/demo-README.txt"
  }
  provisioner "exec" {
    program = "/usr/sbin/chroot"
    args    = ["/opt/sysfield/oci-root", "/bin/sh", "-c", "mkdir -p /var/www/html/demo && mv /tmp/demo-README.txt /var/www/html/demo/README.txt && chmod 644 /var/www/html/demo/README.txt"]
    shell = "none"
  }
}

# ───────────────────────── 防火墙 ─────────────────────────
# 矩阵（IN 白名单，default drop + established/related 放行）：
#   edge      :80     ← 选手(SNAT /14) + 环境子网（notify 经 edge 调开放平台）
#   portal    :80     ← edge(vhost)、config(nonce verify)、api_gw(billing delegate)
#   api_gw    :8081   ← edge(vhost)
#   config    :8500   ← api_gw(SSRF 业务 + relay verify)
#   weblogic  :7001   ← api_gw(SSRF，需 relay_token)
#   notify    :8080   ← weblogic(S2-045 跳板)、api_gw(gw 派发，仅 GET 探测)
#   approval  :8080   ← notify(工作流提交)、api_gw(session verify)
#   redis     :6379   ← notify(租户缓存)
#   mysql     :3306   ← portal(SQLi 业务查询 + billing delegate)
#   jenkins   :8080   ← notify(CI 触发)
#   postgres  :5432   ← jenkins(审计查询)
#   gitea     :3000   ← weblogic(制品)
#   solr      :8983   ← weblogic(检索)
#   wiki      :8090   ← notify(运维文档)
#   status    :80     ← api_gw(健康探测)
#   backup    :80     ← api_gw(SSRF 可达)
#   demo      :80     ← api_gw(SSRF 可达)
#   drupal    :80     ← edge(vhost)
# 其余一律 drop：选手越层直连 portal/api_gw/config/redis/mysql/pg/jenkins 全部不通。

resource "sysbox_firewall" "edge_fw" {
  attach_to       = sysbox_node.edge.id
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
  rule "subnet_http" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.subnet}"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
  rule "snat_entry" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["10.204.0.0/14"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "portal_fw" {
  attach_to       = sysbox_node.portal.id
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
  rule "from_edge" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.edge}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
  rule "from_config" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.config}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "api_gw_fw" {
  attach_to       = sysbox_node.api_gw.id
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
  rule "from_edge" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.edge}/32"]
    destination_ports = ["8081"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "config_fw" {
  attach_to       = sysbox_node.config.id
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
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["8500"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "weblogic_fw" {
  attach_to       = sysbox_node.weblogic.id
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
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["7001"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "notify_fw" {
  attach_to       = sysbox_node.notify.id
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
  rule "from_weblogic" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.weblogic}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "approval_fw" {
  attach_to       = sysbox_node.approval.id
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
  rule "from_notify" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.notify}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "redis_fw" {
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
  rule "from_notify" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.notify}/32"]
    destination_ports = ["6379"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "mysql_fw" {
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
  rule "from_portal" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.portal}/32"]
    destination_ports = ["3306"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "gitea_fw" {
  attach_to       = sysbox_node.gitea.id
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
  rule "from_weblogic" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.weblogic}/32"]
    destination_ports = ["3000"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "postgres_fw" {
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
  rule "from_jenkins" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.jenkins}/32"]
    destination_ports = ["5432"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "jenkins_fw" {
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
  rule "from_notify" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.notify}/32"]
    destination_ports = ["8080"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "backup_fw" {
  attach_to       = sysbox_node.backup.id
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
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "drupal_fw" {
  attach_to       = sysbox_node.drupal.id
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
  rule "from_edge" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.edge}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "solr_fw" {
  attach_to       = sysbox_node.solr.id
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
  rule "from_weblogic" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.weblogic}/32"]
    destination_ports = ["8983"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "wiki_fw" {
  attach_to       = sysbox_node.wiki.id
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
  rule "from_notify" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.notify}/32"]
    destination_ports = ["8090"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "status_fw" {
  attach_to       = sysbox_node.status.id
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
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

resource "sysbox_firewall" "demo_portal_fw" {
  attach_to       = sysbox_node.demo_portal.id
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
  rule "from_api_gw" {
    direction         = "input"
    protocol          = "tcp"
    source_cidrs      = ["${local.api_gw}/32"]
    destination_ports = ["80"]
    states            = ["new"]
    verdict           = "accept"
  }
}

# ───────────────────────── check ─────────────────────────

check "edge_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.edge.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 http://127.0.0.1:80/ >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "edge 服务未就绪"
  }
}

check "portal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.portal.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null 'http://127.0.0.1:80/api2/session.php' && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "portal Discuz/API 未就绪"
  }
}

check "api_gw_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.api_gw.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 http://127.0.0.1:8081/healthz >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "api-gw 未就绪"
  }
}

check "config_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.config.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 http://127.0.0.1:8500/healthz >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "config 未就绪"
  }
}

check "weblogic_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.weblogic.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do wget -q -O /dev/null -T 2 http://127.0.0.1:7001/console/login/LoginForm.jsp && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "weblogic 未就绪"
  }
}

check "notify_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.notify.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:8080/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "notify struts2 未就绪"
  }
}

check "approval_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.approval.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 http://127.0.0.1:8080/healthz >/dev/null && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "approval 未就绪"
  }
}

check "redis_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.redis.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do . /opt/skylark/derived.env 2>/dev/null; redis-cli -a \"$REDIS_AUTH\" ping 2>/dev/null | grep -q PONG && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "redis 未就绪"
  }
}

check "mysql_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.mysql.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do mysqladmin ping -uroot -proot-skylark-2026 >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "mysql 未就绪"
  }
}

check "mysql_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.mysql.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do mysql -uroot -proot-skylark-2026 -N -e 'SELECT COUNT(*) FROM information_schema.routines WHERE routine_name=\"get_billing_export\"' 2>/dev/null | grep -q 1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "billing 存储过程未种入"
  }
}

check "gitea_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.gitea.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:3000/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "gitea 未就绪"
  }
}

check "postgres_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.postgres.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do pg_isready -h 127.0.0.1 >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "postgres 未就绪"
  }
}

check "postgres_seeded" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.postgres.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do . /opt/skylark/derived.env 2>/dev/null; PGPASSWORD=\"$PG_PW\" psql -h 127.0.0.1 -U riskapp -d risk -t -c 'SELECT 1' >/dev/null 2>&1 && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "riskapp 角色未就绪"
  }
}

check "jenkins_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.jenkins.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:8080/login && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "jenkins 未就绪"
  }
}

check "backup_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.backup.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:80/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "backup 未就绪"
  }
}

check "drupal_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.drupal.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -s -m 2 -o /dev/null -w '%%{http_code}' http://127.0.0.1:80/ | grep -qE '200|302' && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "drupal 未就绪"
  }
}

check "solr_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.solr.id
    timeout = 180
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 30); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:8983/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "solr 未就绪"
  }
}

check "wiki_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.wiki.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:8090/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "wiki 未就绪"
  }
}

check "status_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.status.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:80/ && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "status 未就绪"
  }
}

check "demo_up" {
  data "sysbox_exec" "probe" {
    node    = sysbox_node.demo_portal.id
    timeout = 90
    argv = ["/usr/sbin/chroot", "/opt/sysfield/oci-root", "/bin/sh", "-c", "for i in $(seq 1 12); do curl -fsS -m 2 -o /dev/null http://127.0.0.1:80/demo/README.txt && exit 0; sleep 5; done; exit 1"]
  }
  assert {
    condition     = data.sysbox_exec.probe.exit_code == 0
    error_message = "demo 未就绪"
  }
}

# ───────────────────────── outputs ─────────────────────────

output "edge_ip" {
  value = local.edge
}

output "portal_ip" {
  value = local.portal
}
