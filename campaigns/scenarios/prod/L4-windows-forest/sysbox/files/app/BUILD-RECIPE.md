# files/app/ 构建配方 —— CVE-2025-24813 gadget 链选型与依赖清单

状态：**gadget 链已定稿并离线验证**（CC6 + commons-collections 3.2.1 + JDK 8，端到端 RCE 复现）。
未完成项：真实 Tomcat 受影响版本的 partial-PUT 衔接复验（见 §2 与 README），以及镜像构建打产物。

## 1. 漏洞与利用前提（已定档，见 field.sysbox.hcl / tomcat-*.xml）

CVE-2025-24813：Apache Tomcat partial PUT 路径穿越 → 反序列化 RCE。利用需同时满足：

1. `DefaultServlet readonly=false`（`tomcat-web.xml` 已设）—— 允许写入；
2. **partial PUT** 把一个序列化 session 文件写到 `sessions/` 目录；
3. `PersistentManager + FileStore`（`tomcat-context.xml` 已设）—— session 落盘、加载时 `ObjectInputStream.readObject` 反序列化；
4. 反序列化 classpath 上存在可用的 **gadget 链**（本文要选的）。

## 2. 利用步骤（对照验证）

```
1. 用 partial PUT 向 session 目录写一个 .session 文件（内容是 ysoserial 生成的序列化 gadget）。
2. 触发 session 持久化加载（重启 / maxIdleSwap / saveOnRestart）。
3. FileStore 反序列化 → gadget 链执行 → RCE（受限服务身份，落 app shell）。
4. 之后翻 /opt/app/.env 拿 svc-web 凭据 + flag1。
```

## 3. gadget 链 → 依赖对照表（构建时选一条并钉死）

关键约束：链必须在 `app_img` 的 classpath 上。所以「先选链 → 再按链把依赖 JAR 打进 Tomcat 的 lib/」。

> **字节码实测修正（2026-10-10，javap 反汇编 + 本地端到端触发）**：
> 1. ysoserial 的 `CommonsCollections6` 引用 `org.apache.commons.collections.*`（**3.x 命名空间**），
>    `CommonsCollections4` 才引用 `org.apache.commons.collections4.*`（**4.x**）。别按链名数字选 JAR。
> 2. **CC6 必须用 commons-collections 3.2.1，不能用 3.2.2**：3.2.2 给 `InvokerTransformer`
>    加了序列化护栏（默认拒绝不安全反序列化，需 `org.apache.commons.collections.enableUnsafeSerialization=true`），
>    3.2.1 无护栏、可直接触发。
> 3. **RCE 已验证**：ysoserial CC6 生成 → `ObjectInputStream.readObject` 触发 → 命令执行成功
>    （写 /tmp 哨兵文件落地）。CC4 需要 `com.sun.org.apache.xalan` 内部类（TemplatesImpl），
>    在模块化 JDK（9+）下要额外 opens，脆弱，弃用。

| 链（ysoserial） | 依赖 JAR（实测） | 备注 |
|---|---|---|
| `CommonsCollections6` ⭐ | commons-collections **3.2.1**（**不是 3.2.2**）| 首选：JDK 8 免 flag 触发，端到端 RCE 已验证 |
| `CommonsCollections4` | commons-collections **4.0** | 依赖 TemplatesImpl，模块化 JDK 下脆弱，弃用 |
| `CommonsCollections1` | commons-collections **3.1** | JDK≤8u71 且需 `AnnotationInvocationHandler` |
| `CommonsBeanutils1` | commons-beanutils **1.9.2** | 需 `commons-logging` 传递依赖 |
| `Jdk7u21` | **无外部依赖** | 纯 JDK 原生链，但要求 JDK 7（8 部分版本有效） |
| `Groovy1` | groovy runtime | 若 sink 环境带 groovy 才可选 |

> 定稿：**`CommonsCollections6` + commons-collections 3.2.1 + 镜像内 JDK 8**。
> 备验 JAR sha256（v0.0.6 ysoserial）：`commons-collections-3.2.1.jar = 87363a4c94eaabeefd8b930cb059f66b64c9f7d632862f23de3012da7660047b`、
> `commons-collections-3.2.2.jar = eeeae917...`（护栏版，弃用）、`ysoserial-all.jar = 2c9bddd6...`。

## 4. 版本钉死清单（构建时填真实值）

| 组件 | 说明 | 已离线备验（sha256） |
|---|---|---|
| Tomcat | **CVE-2025-24813 受影响区间 = 9.0.0.M1–9.0.98，修复于 9.0.98**（官方 security-9.html，公开 2025-03-10）。选 9.0.98 或更早 | 直连 archive.apache.org 可取 |
| JDK | **镜像内钉 JDK 8**（CC6 免 --add-opens 直接触发；JDK 9+ 需 add-opens 且 CC4 更脆）| 本机 JDK 23 仅验证，镜像钉 JDK 8 |
| commons-collections | **3.2.1**（CC6，无护栏可直接触发；3.2.2 有护栏弃用）| `87363a4c...`（3.2.1）|
| ysoserial | v0.0.6 | `2c9bddd6...`（ysoserial-all.jar） |

## 4.1 本地端到端 RCE 验证结论（2026-10-10，已复现）

- **生成**：`java -cp ysoserial-all.jar ysoserial.GeneratePayload CommonsCollections6 '<cmd>'`
  （JDK 9+ 需 `--add-opens java.base/java.util=ALL-UNNAMED`；镜像内 JDK 8 不需要）。
- **触发**：`ObjectInputStream.readObject` 读入生成的字节流（对应 Tomcat FileStore 加载 .session）。
- **结果**：哨兵命令成功执行（`touch /tmp/l4-rce-pwned` 落地），证明 **CC6+3.2.1 反序列化 → RCE 链路成立**。
- 剩余到比赛落地的衔接：把这个字节流经 **partial PUT** 写成 `.session` 文件 + Tomcat
  `PersistentManager` 加载——这部分是 CVE-2025-24813 本体，需在真实 Tomcat 受影响版本上
  复验（本机无 Tomcat 镜像），不属于 gadget 链选型，已列在 README 未验证项。

## 5. 验证分阶（勿混为一谈，见 README）

- **先** 用 URLDNS gadget（对 `internal.corp` 之类目标发 DNS）验证「反序列化确实被触发」——证明 sink 可达、链路通。
- **再** 换真实 RCE gadget 验证能执行命令（写 `C:\`/`/tmp` 哨兵文件或反弹）。
- 二者是两回事：**URLDNS 通过 ≠ 已 RCE**。交付验收只认第二个。

## 6. 离线 Arch 复现性

- 可复现性：**高**。Tomcat / JDK / commons-collections / ysoserial 全部可在构建时打进 `app_img`（受限 Arch rootfs），运行时不联网。
- 注意：`app` 节点被 ACL 限制只能被 `backend`/`portal` 触达 8443，且无外网——gadget 依赖必须在镜像里预置，不能在比赛时拉取。