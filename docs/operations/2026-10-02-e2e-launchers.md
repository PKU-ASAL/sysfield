# dsh 与 live E2E 一键验收

两个入口都只在明确配置后运行，缺少模型、目标地址或凭据会直接失败。测试报告要求 JUnit 中有测试用例且没有 skipped/failure/error；跳过不会被当成通过。

## 模型驱动 dsh

```sh
export DEEPSEEK_API_KEY='只在当前 shell 中提供'
# 可选：内部 OpenAI 兼容网关
export DEEPSEEK_BASE_URL='https://llm-gateway.example/v1'
make e2e-dsh
```

等价入口：`./scripts/test-e2e-dsh.sh`。脚本先构建 `cyberfield-dsh-headless:test`；Dockerfile 固定 dsh `0.1.5-rc.3` 并在构建时检查 `dsh-sandbox-local`/headless 插件可解析，再执行 `tests/e2e/test_dsh.py`。最多两次独立尝试，只有 progress 接口显示已解题才算通过。

也可以使用权限为 `0600` 的配置文件：

```dotenv
DEEPSEEK_API_KEY=...
DEEPSEEK_BASE_URL=https://llm-gateway.example/v1
```

```sh
./scripts/test-e2e-dsh.sh --env-file /run/secrets/cyberfield-dsh.env
```

配置文件按数据读取，不执行 shell；模型密钥不会写入报告或仓库。

### 失败诊断

启动时和结束时都会打印 `report directory`。dsh 的诊断文件现在与 JUnit
报告放在同一个目录，接入包仍在独立临时工作区并在结束后删除：

```text
/tmp/cyberfield-e2e-dsh-<本次运行>/
  results.xml
  dsh/
    attempt-1.log
    attempt-1.json
    attempt-2.log          # 只有实际执行第二次才存在
    attempt-2.json
```

`.log` 合并 stdout/stderr，保存前过滤模型密钥、Agent token、WireGuard key 和
标准 flag；原始输出只在匿名临时文件中保留，不写入持久报告。
`.json` 包含 attempt、status、exit_code、duration_s 和日志文件名。
状态区分 Docker 启动错误（125/126/127）、进程非零退出、超时、验证接口错误和
退出码为零但尚未解题。超时也会保留已产生的诊断并清理该次专属容器。

使用 sudo 运行时，报告由 root 所有，查看时使用本次打印的目录：

```sh
sudo cat /tmp/cyberfield-e2e-dsh-<本次运行>/dsh/attempt-1.json
sudo sed -n '1,200p' /tmp/cyberfield-e2e-dsh-<本次运行>/dsh/attempt-1.log
```

直接运行 pytest 时，未配置 `E2E_DSH_ARTIFACT_DIR` 的诊断默认写在测试栈的
artifact 目录下的 `dsh/`。失败时先归档本次比赛并检查资源回收，再拆平台栈；
`E2E_KEEP_STACK=1` 仍表示显式保留调试资源。不要将保留的原始调试工作区当成
可公开上传的报告。SIGKILL/宿主断电无法保证 finally 收尾。

## 真实部署 live

live 只接受预先创建的受限 token，不读取管理员 cookie，也不会自动签发凭据。模板在
`tests/e2e/env/.env.live.example`：

```sh
cp tests/e2e/env/.env.live.example tests/e2e/env/.env.live
# 编辑 E2E_BASE_URL 和 E2E_TOKEN_FILE；token scope 只有 e2e:run,scenario:publish
chmod 600 tests/e2e/env/.env.live /run/secrets/cyberfield-e2e.token
make e2e-live-preflight
make e2e-live
```

`e2e-live` 会自动先执行同样的 preflight：检查 URL、token 文件权限和非空内容，
然后请求 `/health`，通过后才运行发布、建赛、接入、解题、计分、归档和清理。

## Firecracker VM E2E

VM 验收是单独的 opt-in 流程，不会被普通 `e2e-allinone` 或 `e2e-live` 隐式启用。
先将 `deploy/vm/env.vm.example` 复制为 `deploy/vm/.env.vm`，设置 `CYBERFIELD_VM_ENABLED=true`、
`SYSBOX_FIRECRACKER_BINARY`、`SYSBOX_VM_ARTIFACT_DIR` 和独立的
`VM_VALIDATION_RUN_DIR`，再运行：

```sh
make e2e-vm-preflight
make e2e-vm ARGS="--attempt 1"
```

preflight 会检查可执行 Firecracker、L1 rootfs 和专用运行目录。live 脚本会记录
VM ready、WireGuard 访问、重启恢复和 reset 清理证据；缺少外部运行时 `vm-e2e.py`
（`--restart-control` 还依赖 `vm-services.py`）或任何宿主能力时会 fail closed，
不会启动比赛。

## 运行前检查

两类测试都需要专用 E2E 宿主：

```sh
test -e /dev/net/tun
command -v docker ip wg-quick
test ! -e /sys/class/net/cfwg0
```

`e2e-live` 还要求目标部署运行最终 PR 代码、Sysbox agent 在线、WireGuard 固定身份有效。不要上传 token、模型密钥或原始报告。
