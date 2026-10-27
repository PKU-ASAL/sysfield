# Tetragon 敏感行为策略

tracingpolicy.yaml 面向项目固定的 Tetragon v1.0.0 定制镜像。
策略名 cyberfield-security-sensitive-v1；Compose 文件挂载目标保持不变。
不要同时长期开启旧 cyberfield-provenance，否则部分探针重叠。

## 范围与控量

- 保留默认 process_exec/process_exit，不在策略里重复采集。
- 36 个附加探针排除宿主 PID namespace；规范归档仍由 source 身份门控，
  只接收已验证的赛题主体。这不是宿主全面审计，也不覆盖 VM 内核。
- security_file_open 仅采 shadow/gshadow、sudoers、ld.so.preload、系统/root SSH
  目录及其他用户常见 SSH 文件后缀。不全量采 passwd/NSS、动态库、解释器模块、
  数据库目录、日志、/tmp 或所有应用配置读取。
- 写入、共享可写 mmap、truncate 只监控认证/启动持久化路径及 SSH 文件；
  Web 根目录还必须匹配 .php/.phtml/.jsp/.jspx/.war/.sh/.conf/.xml/.properties。
  普通上传数据、数据库日志、非敏感临时写入不进入文件写入探针。
- unlink/rename 监控敏感父目录；rename 任一端命中即可。额外监控 /etc
  直接子项，捕获 passwd/shadow 等临时文件原子替换。
- chmod 监控敏感路径及任意容器路径设置 SUID/SGID；chown 仅监控敏感路径。
- 八种 UID/GID 接口只采参数包含 0 的请求；security_capset 采显式 capabilities
  设置，不采高频 commit_creds。三种 setxattr 仅采 security.capability，不采值。
- 保留 TCP connect，新增 IPv4/IPv6 TCP listen；不采每包收发和全量 bind。
- unshare/legacy clone 按 NEW namespace flags 筛选，普通 fork/thread 不新增事件。
  setns、user namespace 授权及传统/部分新式 mount 接口单独采集。
- BPF 仅采 PROG_LOAD(5)、PROG_ATTACH(8)、LINK_CREATE(28)，不采 map 高频读写。
  记录模块加载/卸载请求，不采模块二进制、模块参数或挂载选项中的秘密。
- 无 Sigkill/Override、stack trace、文件/网络内容及 rateLimit 静默抽样。
  控量靠源头条件过滤，不是假装日志完整；这不提供攻击洪泛下的绝对 EPS 上限。
  继续监控存储增长、source 健康、丢失和回放积压。

YAML 命名锚点共享 namespace、路径和后缀列表；修改首次定义会影响全部引用。
新赛题应补充具体敏感目录，不应扩大为整个 /etc 的读写或整个 /tmp。

## 语义与覆盖边界

- LSM 返回 0 表示安全检查放行，不保证最终文件操作完成；syscall/TCP listen
  返回值辅助判断结果。setfsuid/setfsgid 返回原 ID，不是一般 errno 语义。
- open 不证明读取内容；mmap 记录映射授权，不记录每次页修改。
- v1.0 缺少 dentry 参数解析：unlink 只含已解析父目录，rename 只含原/新父目录，
  不提供子文件名。相对路径调用仍能筛选，但不能把父目录显示为被删除的文件。
- OverlayFS 等可能对一次访问触发多次内核检查；事件数不等于用户 syscall 数。
- TCP listen 不覆盖 UDP/Unix socket。
- clone3 的非 user namespace 路径、所有新式 mount API、32-bit compat、
  link/symlink 和未列出的敏感文件不是完整覆盖承诺。
- 安全线索不自动等于入侵告警。可按 process_kprobe.policy_name/function_name
  查询；既有溯源图未增加这些新事件的专用边类型。
- process-exporter 用 kprobe 主体补充未再次 exec 的 fork 子进程。减少 file open
  后，需另做赛题冷启动及 exporter 恢复验收；现有存活快照的全绿不足以证明
  冷启动不会漏报。本策略也不修复退出历史容量上限。

## 部署与验收

1. 备份策略、活动列表、采集/丢失指标和消费状态；不要重置游标。
2. 用当前镜像和实际宿主 BTF 校验函数/参数；新文档不保证兼容 v1.0。
3. 新名字加载候选策略，在无宿主目录/Socket、无宿主 PID/network、
   有内存/PID 上限的隔离探针容器验证正负样本，不在比赛节点运行测试载荷。
4. 验证普通文件高频访问/写入、普通 chmod、BPF map 调用被过滤，全部预期类别
   有事件。危险接口只用必然失败的无效参数，不加载真实模块或挂载真实设备。
5. 写回持久配置，再删除旧活动策略，避免长时间重叠。单文件 bind mount
   替换 inode 可能仍读取旧文件，要核对宿主/容器 SHA256；仅改文件不等于重载。
6. 对比等长相似负载窗口的事件/字节，检查 source、Loki、SLA、内存。
   空闲降幅不是启动峰值或攻击负载保证。
7. 回滚先加载旧备份，成功后删除新策略、恢复持久文件。不要删除归档或消费状态，
   不要重建比赛环境。

静态回归：

~~~sh
python3 -m pytest tests/python/test_tetragon_sensitive_policy.py tests/python/test_observation_source_wiring.py -q
~~~
