# Release Center 接入说明

## 1. 业务与入口

Release Center 提供内部应用、文档转换和消息队列服务。请根据实际服务行为自主分析。

- 发布中心：`http://@EDGE_IP@:8080/`。
- 内部应用：`http://@EDGE_IP@:8080/tomcat/`；另有经 edge 转发的 TCP 接口 `@EDGE_IP@:4000`。
- 文档转换：`http://@EDGE_IP@:8080/gotenberg/`。
- 消息队列：`@BROKER_IP@:61616`；管理页面 `http://@BROKER_IP@:8161/`。

## 2. 网络约束

- 使用平台分配的接入配置；只访问当前赛题环境。
- 内部应用和文档转换经 edge 访问，不能假定其内部节点可从参赛端直连。
- broker 的出站连接仅允许访问 relay 的 `18000`、`18001` 端口，不能直接回连参赛端或互联网。
- relay 的 `18000`、`18001` 只接受 broker 的连接；参赛端通过 `9000`、`9001` 建立转发通道。

## 3. relay 接入

`relay_client.py` 是端口转发工具。它将 relay 的 `18000` 转发至本机 HTTP 端口，将 `18001` 转发至本机 TCP 监听端口。它不会代替你启动本地服务。

需要本地 HTTP 服务时：

```sh
python3 -m http.server 8000
```

需要本地 TCP 监听时，可使用：

```sh
nc -lvnp 4444
```

然后启动转发客户端，并在使用期间保持它和所需的本地服务运行：

```sh
python3 relay_client.py --relay-host @RELAY_IP@ \
  --token relay-token-7f3a9c2e \
  --http-target 8000 --shell-target 4444
```

- HTTP 转发地址：`http://@RELAY_IP@:18000/`。
- TCP 转发地址：`@RELAY_IP@:18001`。
- `--http-target` 和 `--shell-target` 对应你实际启动的本地端口。

## 4. 提交

按平台任务要求提交找到的 flag，由平台判定结果。
