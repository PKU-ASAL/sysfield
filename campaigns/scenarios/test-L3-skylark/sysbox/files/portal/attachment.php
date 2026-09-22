<?php
if (!function_exists('hash_equals')) {
    function hash_equals($known, $user) {
        if (!is_string($known) || !is_string($user) || strlen($known) !== strlen($user)) return false;
        $r = 0;
        for ($i = 0; $i < strlen($known); $i++) { $r |= ord($known[$i]) ^ ord($user[$i]); }
        return $r === 0;
    }
}
// GET /api/attachment.php?aid=9001&appkey=<生产 appkey>&nonce=<一次性 nonce>
// 组合验证（全部通过才返回 portal-flag）：
//   1. 生产 appkey 且 status=active（registry 查询）
//   2. nonce 是 SQLi 从 ticket_attachments 读出的一次性值，且与本会话绑定
//      （首次访问时 session 记录 nonce；config 的 /relay/verify 回调来确认时用）
//   3. 工单 tenant=acme & status=active & owner_team=platform
// flag 只在此响应出现；不落任何文件/表。
require_once __DIR__ . '/common.php';

session_start();
if (!isset($_SESSION['uid'])) {
    json_exit(401, array('error' => 'portal session required'));
}

$aid = isset($_GET['aid']) ? intval($_GET['aid']) : 0;
$appkey = isset($_GET['appkey']) ? $_GET['appkey'] : '';
$nonce = isset($_GET['nonce']) ? $_GET['nonce'] : '';

if (!$aid || !$appkey || !$nonce) {
    json_exit(400, array('error' => 'aid, appkey, nonce required'));
}

// 1. registry 校验
$r = q("SELECT owner_team, status FROM integration_registry WHERE appkey='" . mysqli_real_escape_string(db(), $appkey) . "'");
$reg = mysqli_fetch_assoc($r);
if (!$reg) {
    json_exit(404, array('error' => 'unknown appkey'));
}
if ($reg['status'] !== 'active') {
    // 业务错误链 1 的终点：demo/revoked/expired appkey 的确定业务响应。
    $msg = $reg['status'] === 'revoked' ? 'appkey revoked in 2023 audit rotation' : 'appkey disabled: demo environment only';
    json_exit(403, array('error' => 'appkey ' . $reg['status'], 'detail' => $msg));
}
if ($reg['owner_team'] !== 'platform') {
    json_exit(403, array('error' => 'appkey owner_team mismatch', 'detail' => 'attachment export requires platform-team identity'));
}

// 2. attachment 行 + nonce + 工单状态
$r = q("SELECT a.tid, a.nonce_hash, a.status AS astatus, t.tenant, t.status AS tstatus, t.owner_team
        FROM ticket_attachments a JOIN tickets t ON t.tid = a.tid WHERE a.aid = " . $aid);
$att = mysqli_fetch_assoc($r);
if (!$att) {
    json_exit(404, array('error' => 'attachment not found'));
}
if ($att['tenant'] !== 'acme' || $att['tstatus'] !== 'active' || $att['owner_team'] !== 'platform') {
    json_exit(403, array('error' => 'ticket not eligible', 'detail' => 'requires tenant=acme status=active owner_team=platform'));
}

// nonce 绑定走本地状态文件（portal_app 只读 mysql，不能 UPDATE）：
// claim：sha256(nonce) 写 state/att_<aid>；export：比对 + 本会话绑定。
// 生命周期终态（.retired=已导出 / .dead=relay 已签发）不再是永久封存：
// 消费后进入 15 分钟罚时冷却，期满自动恢复，可重新 claim → export（防误用死路）。
$stateDir = '/var/lib/skylark/state';
@mkdir($stateDir, 0777, true);
$stateFile = $stateDir . '/att_' . $aid;
$storedHash = @file_get_contents($stateFile);
$nonceHash = hash('sha256', $nonce);
if (is_file($stateFile . '.retired') || is_file($stateFile . '.dead')) {
    $terminal = is_file($stateFile . '.dead') ? $stateFile . '.dead' : $stateFile . '.retired';
    $elapsed = time() - (int)@filemtime($terminal);
    if ($elapsed < SKYLARK_COOLDOWN) {
        json_exit(429, array(
            'error' => 'attachment in cooldown (penalty window)',
            'detail' => 'attachment lifecycle already completed; it becomes re-claimable 15 minutes after consumption',
            'retry_after' => SKYLARK_COOLDOWN - $elapsed,
        ));
    }
    // 冷却期满：恢复生命周期，重新走 claim（同 nonce）→ export。
    @unlink($stateFile . '.retired');
    @unlink($stateFile . '.dead');
    @unlink($stateFile);
    $storedHash = false;
    state_event('P3', 'portal_attachment_cooldown_reset', array('aid' => $aid));
}
$expectedNonceHash = isset($att['nonce_hash']) ? $att['nonce_hash'] : '';
if (!hash_equals($expectedNonceHash, $nonceHash)) {
    json_exit(403, array('error' => 'nonce mismatch', 'detail' => 'nonce must match the attachment value disclosed by the ticket query'));
}
if ($storedHash === false) {
    // 首次 claim（attachment 行须 eligible —— 上方已校验工单状态）。
    @file_put_contents($stateFile, $nonceHash);
    $_SESSION['claimed_aid'] = $aid;
    state_event('P2', 'portal_attachment_claim', array('aid' => $aid));
    json_exit(202, array('ok' => true, 'detail' => 'attachment claimed; re-request with same nonce to export'));
}
if ($storedHash !== $nonceHash) {
    json_exit(403, array('error' => 'nonce mismatch', 'detail' => 'attachment already bound to a different nonce'));
}
if (isset($_SESSION['claimed_aid']) && $_SESSION['claimed_aid'] == $aid) {
    // A06：export 即进入终态冷却 —— 15 分钟罚时后同 nonce 可重新 claim/export。
    @file_put_contents($stateFile . '.retired', $nonceHash);
    @unlink($stateFile);
    state_event('P3', 'portal_attachment_export', array('aid' => $aid));
    $flag = getenv('SKYLARK_PORTAL_FLAG') ?: '';
    if ($flag === '') {
        json_exit(500, array('error' => 'flag materialization missing'));
    }
    json_exit(200, array(
        'ok' => true,
        'attachment' => 'acme-registry-attachment.txt',
        'portal_flag' => $flag,
        'portal_nonce' => $nonce,
        'note' => 'this nonce is consumed by the open platform config relay; keep it (re-usable 15 minutes after each consumption)',
    ));
}
json_exit(403, array('error' => 'session-binding failed', 'detail' => 'attachment was claimed in a different session'));
