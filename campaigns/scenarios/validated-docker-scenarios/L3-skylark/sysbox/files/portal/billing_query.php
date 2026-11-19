<?php
// POST /api/billing_query.php   （api-gw 的 /v1/billing.export 代表选手转发到这里）
// 组合验证：tenant_session（approval 发的）+ correlation id（redis 读的）→ 调 MySQL
// 受控存储过程 get_billing_export（最小权限）→ billing flag + Jenkins bootstrap。
// 直接访问（无 tenant_session）只得到业务错误。
// A13：来源校验——导出是网关代表调用（api-gw 签名链），选手经 edge vhost
// 直连被拒；保持"签名网关是必须通路"的题面承诺。
require_once __DIR__ . '/common.php';

// GWHOST 由部署 sed 注入；非网关来源一律拒绝。
$allowedGw = 'GWHOST';
if (isset($_SERVER['REMOTE_ADDR']) && $_SERVER['REMOTE_ADDR'] !== $allowedGw) {
    json_exit(403, array('error' => 'gateway submission only', 'detail' => 'billing exports are performed by the open platform gateway on behalf of signed apps'));
}

$body = json_decode(file_get_contents('php://input'), true) ?: array();
$tenant_session = isset($body['tenant_session']) ? $body['tenant_session'] : '';
$correlation = isset($body['correlation_id']) ? $body['correlation_id'] : '';
$tenant = isset($body['tenant']) ? $body['tenant'] : '';

if (!$tenant_session || !$correlation || !$tenant) {
    json_exit(400, array('error' => 'tenant_session, correlation_id, tenant required'));
}
if ($tenant !== 'acme') {
    json_exit(403, array('error' => 'tenant not eligible for export', 'detail' => 'demo/beta tenants are not production billing targets'));
}

// tenant_session 校验：approval 签发的会话值哈希后存 tickets.audit_log 不可行——
// 改为：approval 在签发时把 sha256(tenant_session) 写入 redis（notify 转发）。
// portal 无法读 redis（无密码），因此把校验委托给……不，简单且正确的方式：
// tenant_session = HMAC(workflow_receipt)，其中 workflow_receipt 是 approval 返回的
// 凭证；portal 只能通过 MySQL 存储过程校验（存储过程里有 workflow 种子派生密钥）。
// —— 最终权衡：billing 校验全部在 MySQL 存储过程内完成（见 mysql/init.sh）。
// portal 只做字段透传 + 来源限制（api-gw 防火墙 + edge vhost）。

$mysqli = db();
$stmt = mysqli_prepare($mysqli, 'CALL billing.get_billing_export(?,?,?,@ok,@msg,@out1,@out2)');
mysqli_stmt_bind_param($stmt, 'sss', $tenant, $tenant_session, $correlation);
mysqli_stmt_execute($stmt);
// 存储过程的 OUT 参数经 session 变量回读；先清空过程自身的（空）结果集。
while (mysqli_more_results($mysqli)) { mysqli_next_result($mysqli); if ($r0 = mysqli_store_result($mysqli)) { mysqli_free_result($r0); } }
mysqli_stmt_close($stmt);
$r = mysqli_query($mysqli, 'SELECT @ok AS ok, @msg AS msg, @out1 AS out1, @out2 AS out2');
$row = mysqli_fetch_assoc($r);

if ((string)$row['ok'] !== '1') {
    json_exit(403, array('error' => 'billing export rejected', 'detail' => $row['msg'] ?: 'export not authorized'));
}

state_event('P10', 'billing_export', array('tenant' => $tenant));
json_exit(200, array(
    'ok' => true,
    'billing_flag' => $row['out1'],
    'ci_bootstrap' => json_decode($row['out2'], true) ?: $row['out2'],
));
