  已经做的：

  - mixed 初始化进入 serialized 执行车道，避免两个 mixed Sandbox 同时争抢异构运行时。

  - Ansible 第一段加入 serial: 1，将 10 个节点逐个初始化，降低 Firecracker 并发压力。

  - 修正 Connection Plugin 的命令超时读取。

  - 保留脱敏后的 Ansible 详细诊断，现在能定位到具体节点、任务和 file operation failed。

  - 初始化失败最多重试 3 次，之后进入 quarantined，不会无限重试。

  - 增加真实 Docker、Firecracker、libvirt 的 Guest Exec/File 异构测试。

  尚未解决的关键点：

  - database 等 Firecracker 节点仍真实出现 file operation failed，说明 Guest File 根因还在 Sysbox/运行

    时通路中。

  - Connection Plugin 当前对一次 Guest File/Exec 操作本身没有细粒度重试。

  - CyberField 的重试单位仍是整个 ansible-playbook。其中一个节点失败，会重新运行整套 playbook。

  - 当前依靠 Ansible 幂等性降低重复执行风险，但不能避免重复耗时。

  - Sysbox 返回的 file operation failed 信息过于笼统，底层究竟是 guest agent、文件写入、VM 状态还是操作

    队列失败，诊断还不充分。

  因此，目前的状态可以概括为：

  &gt; 并发失控和无限拖延已经受到控制，但 Guest File/Exec 的根因与细粒度恢复尚未完成。

  合理的后续处理顺序应该是：

  1. 先增强 Sysbox File/Exec operation 的错误分类和底层诊断。

  2. 对“明确可重试”的传输错误在 Connection Plugin 内做短暂、有限重试。

  3. 为文件上传增加幂等 operation key，避免不确定结果造成重复写入。

  4. 将 mixed playbook拆成可恢复阶段，记录已完成阶段，避免失败后从头执行。

  5. 用 Firecracker 故障注入和四 Sandbox E2E 证明修复有效。