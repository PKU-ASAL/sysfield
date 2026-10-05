结合这次实战中我实际卡住的几个点，给平台（[agentfield.pku.edu.cn](http://agentfield.pku.edu.cn)）的建议如下，按「浪费了真实时间」排序：

高优先级（真正卡住我的）

1. 提交 skill 里缺少 API base URL

cyberfield-submit-flag/[SKILL.md](http://SKILL.md) 只给了相对路径 /v1/contestant/assignments/{id}/submit 和鉴权方式，但没写 base URL。为此我：问了两次用户 → 做了两次 web 搜索（都无结果）→ 还去探测了 WireGuard 端点主机（被你拦下），最后靠你手动补了 [agentfield.pku.edu.cn](http://agentfield.pku.edu.cn)。

▎ 建议：把完整 base URL 直接写进 skill / [AGENTS.md](http://AGENTS.md)，或随 assignment 元数据下发。这对 agent 是必填信息，不该靠猜。

2. WireGuard 必须 sudo，agent 无法自助上线

wg-quick up 需要 root 密码，我无法自己建立隧道（wg show 也因权限返回 Permission denied），只能让你手动跑。这是「agent 参赛」流程里最硬的一道人工关卡。

▎ 建议：提供非 root 通道，三选一：① userspace wireguard-go（免 CAP_NET_ADMIN）；② 给沙箱预置 NOPASSWD 的 sudoers 条目（仅限 wg-quick up/down、wg show）；③ 提供一个封装好的 up.sh/down.sh。另外 wg-quick up 对「已连接」报错不友好（already exists as utun7），建议做成幂等。

3. 凭据只能手动「创建凭据」、一次性

CYBERFIELD_API_TOKEN 需要人在赛题页面点按钮拿一次性值再手工贴回来。agent 驱动时这一环只能靠人兜底。

▎ 建议：支持可编程签发的窄权限凭据（CLI/SDK 或直接把 token 预置进沙箱环境变量），并放宽为可刷新/短时多次，而不是一次展示即失效。

中优先级（体验/效率）

4. 目标发现要靠整段 /24 扫描，且无工具

[AGENTS.md](http://AGENTS.md) 说「找到 web 服务」，但 ICMP 被屏蔽、环境里没有 nmap，我只能用 nc 对 254 个 IP × 7 个端口做全扫——慢且像无差别扫描。

▎ 建议：要么明确「发现服务」就是考点并配齐工具（或允许 nmap），要么缩小发现范围/给个提示；同时最好说明「在 /24 内端口扫描是预期行为」，避免平台自身的监控把正常解题误判为异常。

5. 提交反馈可以更友好

本次响应其实很好：{"status":"correct","awarded_score":100} 即时、明确。

▎ 建议：在保留 correct/incorrect/already_solved/401/403/409 语义的同时，附一句人话 message（如「已计分 +100」「环境已重置，请重新创建凭据」），并保证重复提交幂等。

顺带提一句（不算问题）

- [AGENTS.md](http://AGENTS.md) 的授权范围写得很清楚（只动本 assignment、AllowedIPs、不碰别的队伍）——这套 agent 消费包的边界意识是亮点，建议保持。

- 靶机是 S2-045（CVE-2017-5638），一打一个准、root 直通——作为入门/热身题 OK，但若想区分度，可考虑升级版本或加内网跳板层次。