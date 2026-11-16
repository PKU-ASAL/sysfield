
## E2E 架构分层

真实套件沿用 `tests/e2e/harness/` 的 API、等待、报告和清理能力，新增三层：

```text
tests/e2e/infrastructure/
  workers.py       provider 无关的 worker 规格、归属安全生命周期
  firecracker.py   Firecracker 制品/VM provider 适配边界

tests/e2e/suites/
  multihost.py     双 worker 能力套件入口，不包含具体赛题解题

tests/e2e/unit/
  test_worker_cluster.py
  test_firecracker_provider.py
```

`WorkerProvider` 只定义 `provision/inspect/destroy`；Fake provider 用于编排单测，物理机 provider 将来实现同一接口。`WorkerCluster` 只销毁当前 run ID、worker 名称、端点和 provider identity 全部匹配的资源；部分创建失败按反向顺序回收，清理失败不能覆盖原始测试异常，且外部接管资源时拒绝删除。

Firecracker 当前是 plan-only provider：缺少已核验的 worker guest 模板时显式拒绝启动。多宿主 suite 要求恰好两个 worker，不能把两个同宿主 agent 伪装成多节点。

## 当前验证

- `tests/e2e/unit/test_worker_cluster.py`、`test_firecracker_provider.py` 与 `tests/python/test_worker_vm_plan.py`：20 项通过。
- 预检只读核验仍使用独立制品摘要和私有测试地址；不启动 VM、不改网络、不复制服务身份。
- 真实 worker VM、Docker/Sysbox/WireGuard/Tetragon readiness、placement、库存、跨节点观测归属和清理证据尚未验收。

下一步先构建专用 worker rootfs（包含 Docker/WireGuard 和经核验的观测依赖），再实现 Firecracker provider 的受控启动/inspect/destroy；完成单 worker 后才启用双 worker 多宿主 suite。
