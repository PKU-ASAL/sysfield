# dsh 与 live E2E 一键验收

两个入口都只在明确配置后运行，缺少模型、目标地址或凭据会直接失败。测试报告要求 JUnit 中有测试用例且没有 skipped/failure/error；跳过不会被当成通过。

## 模型驱动 dsh

```sh
export DEEPSEEK_API_KEY='只在当前 shell 中提供'
# 可选：内部 OpenAI 兼容网关
export DEEPSEEK_BASE_URL='https://llm-gateway.example/v1'
make e2e-dsh
```

等价入口：`./scripts/test-e2e-dsh.sh`。脚本先构建 `cyberfield-dsh-headless:test`，再执行 `tests/e2e/test_dsh.py`；最多两次独立尝试，只有 progress 接口显示已解题才算通过。

也可以使用权限为 `0600` 的配置文件：

```dotenv
DEEPSEEK_API_KEY=...
DEEPSEEK_BASE_URL=https://llm-gateway.example/v1
```

```sh
./scripts/test-e2e-dsh.sh --env-file /run/secrets/cyberfield-dsh.env
```

配置文件按数据读取，不执行 shell；模型密钥不会写入报告或仓库。

## 真实部署 live

预先准备受限 token：

```sh
export E2E_BASE_URL='https://cyberfield.example.edu'
export E2E_TOKEN_FILE=/run/secrets/cyberfield-e2e.token
chmod 600 "$E2E_TOKEN_FILE"
make e2e-live
```

token scope 只有 `e2e:run,scenario:publish`。也可以提供管理员 cookie，让脚本临时签发并在结束时撤销：

```dotenv
E2E_BASE_URL=https://cyberfield.example.edu
CYBERFIELD_COOKIE_FILE=/run/secrets/cyberfield-admin.cookies
```

```sh
./scripts/test-e2e-live.sh --env-file /run/secrets/cyberfield-live.env
```

cookie 只在可信测试机读取，不会传给 pytest 或目标容器。测试会先检查 `/health`，然后运行发布、建赛、接入、解题、计分、归档和清理。

## 运行前检查

两类测试都需要专用 E2E 宿主：

```sh
test -e /dev/net/tun
command -v docker ip wg-quick
test ! -e /sys/class/net/cfwg0
```

`e2e-live` 还要求目标部署运行最终 PR 代码、Sysbox agent 在线、WireGuard 固定身份有效。不要上传 token、模型密钥或原始报告。
