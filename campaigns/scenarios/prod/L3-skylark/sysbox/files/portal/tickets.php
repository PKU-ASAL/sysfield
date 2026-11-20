<?php
// GET /api/tickets.php?filter=<SQL 片段>
// 工单筛选 SQLi（业务动作）：filter 直接拼进 WHERE；返回分页裁剪后的工单视图。
// 通过 SQLi 查出 integration_registry 的 active 生产 appkey/appsecret 与
// attachment nonce（存于 ticket_attachments.nonce_value 字段，SQLi 才可见）。
require_once __DIR__ . '/common.php';

session_start();
if (!isset($_SESSION['uid']) || $_SESSION['role'] !== 'staff') {
    json_exit(401, array('error' => 'portal session required'));
}

if (!isset($_GET['filter'])) {
    json_exit(200, array('hint' => 'filter parameter is a raw SQL condition applied to the tickets view'));
}

// 只接受 staff 会话（session.php 弱点拿到）。filter 未做任何转义——SQLi 面。
$raw = urldecode($_GET['filter']);
if (stripos($raw, "'") === false && stripos($raw, ' ') === false) {
    // 简单词形也放行（如 tid=1001）
}
$sql = "SELECT tid, tenant, owner_team, subject, status FROM tickets WHERE " . $raw . " ORDER BY tid LIMIT 20";
$r = mysqli_query(db(), $sql);
if ($r === false) {
    json_exit(400, array('error' => 'bad filter', 'detail' => mysqli_error(db())));
}

$rows = array();
while ($row = mysqli_fetch_assoc($r)) {
    // 字段裁剪：正常视图不含 attachment/nonce/registry 字段。
    $rows[] = $row;
}

// 若 filter 里 UNION/子查询命中了 registry 或 attachments 列，结果原样返回——
// 这是 SQLi 的价值：active appkey/appsecret/nonce 只能这样读出来。
$hasRegistry = stripos($raw, 'integration_registry') !== false;
$hasNonce = stripos($raw, 'nonce_hash') !== false || stripos($raw, 'nonce_value') !== false;

state_event('P1', 'portal_tickets_sqli', array('sqli' => true, 'registry' => $hasRegistry, 'nonce' => $hasNonce));

json_exit(200, array(
    'count' => count($rows),
    'tickets' => $rows,
    'note' => 'production tenants: acme/beta-corp/gamma; demo tenant: demo (sales sample)',
));
