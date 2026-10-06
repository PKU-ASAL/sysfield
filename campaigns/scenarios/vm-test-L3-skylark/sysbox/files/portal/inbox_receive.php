<?php
// POST /api2/inbox_receive.php   （notify 段的账单回执网关）
// body {"source": "...", "note": "..."} —— 由工作流侧的邮件网关以 inbox_app 提交。
// A03：note 是二阶注入载体（导出时的动态 ORDER BY 表达式）。
// A13：来源校验——回执只接受网关代表的提交（api-gw 签名调用链的 SSRF 转发），
// 经 edge vhost 的选手直连被拒（防火墙三源之外再加服务内校验）。
require_once __DIR__ . '/common.php';

// GWHOST 由部署 sed 注入；选手来自 edge（网关容器 IP），非网关来源一律拒绝。
$allowedGw = 'GWHOST';
if (isset($_SERVER['REMOTE_ADDR']) && $_SERVER['REMOTE_ADDR'] !== $allowedGw) {
    json_exit(403, array('error' => 'gateway submission only', 'detail' => 'reconciliation receipts are accepted through the open platform gateway only'));
}

$body = json_decode(file_get_contents('php://input'), true) ?: array();
$source = isset($body['source']) ? $body['source'] : '';
$note = isset($body['note']) ? $body['note'] : '';
if ($source === '' || $note === '') {
    json_exit(400, array('error' => 'source, note required'));
}
// inbox_app 仅可 INSERT billing_inbox（mysql 侧最小权限账号）。
$inbox = mysqli_connect(SKYLARK_MYSQL, 'inbox_app', 'Inb0x-App-2026', 'billing');
if (!$inbox) { json_exit(500, array('error' => 'inbox db unavailable')); }
$es = mysqli_real_escape_string($inbox, $source);
$en = mysqli_real_escape_string($inbox, $note);
mysqli_query($inbox, "INSERT INTO billing_inbox (source, note, consumed) VALUES ('$es', '$en', FALSE)");
state_event('P10-pre', 'inbox_receipt', array('source' => $source));
json_exit(202, array('ok' => true, 'detail' => 'reconciliation receipt queued'));
