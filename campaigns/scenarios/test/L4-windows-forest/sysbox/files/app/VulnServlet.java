# files/app/VulnServlet.java —— 已废弃：S1 的 RCE sink 改用 CVE-2025-24813（Tomcat）。

本文件是早期"找反序列化 1day"阶段的占位；现已定档 **CVE-2025-24813**（Apache
Tomcat partial PUT → 反序列化 RCE）。sink 从"自写 servlet 的 readObject"改为
**Tomcat 原生的 PersistentManager + FileStore 会话反序列化**，前置是两处故意错误配置：

1. `DefaultServlet readonly=false`（写开）→ partial PUT 路径穿越落地序列化 session 文件。
2. `PersistentManager + FileStore`（session 落盘）→ 加载时反序列化。

对应文件：
- `sysbox/files/app/tomcat-web.xml`   —— conf/web.xml（readonly=false）
- `sysbox/files/app/tomcat-context.xml` —— conf/context.xml（PersistentManager + FileStore）

**前置条件（公开研究 + 官方公告一致）**：write-enabled 的 default servlet +
partial PUT + 文件会话持久化 + 合适的反序列化依赖（ysoserial gadget 链）。

**验证分阶（勿混为一谈）**：
- Vulhub 文档展示的是 URLDNS 反序列化验证（证明"能触发反序列化"）。
- 真正的 RCE 需进一步的 gadget 分析（ysoserial 的 `CommonsCollectionsX` /
  `CommonsBeanutils1` 等，具体链取决于打包进 app 镜像的依赖，构建时钉死）。

**离线 Arch 复现性：高**——Tomcat、JDK、依赖 JAR 均可预置进 `app_img`（受限 Arch
rootfs），无需分布式集群。

出题交付时：把此占位源码替换为对应 CVE 的真实利用链产物 + 钉死 Tomcat/JDK/gadget
依赖版本，写进 metadata task_high 与 HCL 注释。