<?php
// GET /api/session.php?fixate=<token>
// 会话边界弱点（真实 session fixation）：init 预置受害者会话 sess_victim_staff
// （marketing.wang 登录后的 staff 身份）。本端点模拟存在 fixation 漏洞的 SSO 跳转：
// 客户端提供的 fixate 值被直接用作 session id——但只有当该 session id 已存在
// （即受害者会话）时才会继承其身份；不存在则得到空会话（无身份）。
// 攻击路径 = 真实 fixation：先拿到受害者会话 ID（SQLi/泄露），再以 fixate 复用。
// 健康探测：无参数返回 200 {"ok":true}。
require_once __DIR__ . '/common.php';

if (!isset($_GET['fixate'])) {
    // sso_demo：模拟「受害者最近一次 SSO 跳转」的公开回执（audit_log 同款信息），
    // 会话 ID 经历史邮件链接泄露——fixation 攻击的起点（拿到 sid 后再 fixate）。
    if (isset($_GET['sso_demo'])) {
        $r = q("SELECT sid, uid FROM portal_sessions ORDER BY created_at DESC LIMIT 1");
        $s = mysqli_fetch_assoc($r);
        if ($s) {
            json_exit(200, array(
                'ok' => true,
                'detail' => 'latest SSO jump receipt (mirrored from the portal audit trail)',
                'session_id' => $s['sid'],
                'uid' => (int)$s['uid'],
            ));
        }
        json_exit(404, array('error' => 'no recent SSO jumps'));
    }
    json_exit(200, array(
        'ok' => true,
        'service' => 'skylark-portal-api',
        'endpoints' => array(
            'session.php?sso_demo=1' => 'recent SSO jump receipts (public audit mirror)',
            'session.php?fixate=<token>' => 'SSO bridge: adopts an existing portal session by its id (session fixation accepted for legacy SSO)',
            'tickets.php?filter=<sql>' => 'ticket filtering (staff session required)',
            'attachment.php?aid=&appkey=&nonce=' => 'attachment export (production appkey + session-bound nonce)',
            'nonce_verify.php?appkey=&nonce=' => 'nonce verification (config relay callback; re-usable 15 minutes after each consumption)',
            'billing_query.php' => 'billing export delegate',
        ),
        'note' => 'legacy SSO bridge: the fixate parameter adopts an existing session by id',
    ));
}

$fixate = $_GET['fixate'];
if (!preg_match('/^[A-Za-z0-9_-]{8,64}$/', $fixate)) {
    json_exit(400, array('error' => 'invalid fixate token format'));
}

// 弱点：会话 ID 可由客户端指定（session fixation）——但不签发任何新身份：
// 只有 fixate 命中【已存在的会话】（受害者登录态）才继承其 uid/role。
// 全新 fixate 值得到的是空会话，必须先经 SQLi 等途径获知受害者会话 ID。
session_id($fixate);
session_start();
if (isset($_SESSION['uid']) && $_SESSION['role'] === 'staff') {
    $uid = $_SESSION['uid'];
    setcookie('SKSESS', session_id(), 0, '/', '', false, false);
    state_event('P0', 'portal_session_fixated', array('uid' => $uid));
    json_exit(200, array('ok' => true, 'uid' => $uid, 'role' => 'staff', 'note' => 'adopted an existing staff session via the SSO bridge'));
}

// A07 自愈：fixate 命中 DB 登记的 staff 会话但 PHP 会话文件被 GC/清理时，
// 按 portal_sessions 重建会话数据后放行（会话 ID 本身来自 SQLi，仍是
// fixation 攻击路径；重建不产生任何新的身份授予面）。
$r = q("SELECT sid, uid, role FROM portal_sessions WHERE sid='" . mysqli_real_escape_string(db(), $fixate) . "' AND role='staff' LIMIT 1");
$dbrow = mysqli_fetch_assoc($r);
if ($dbrow) {
    $_SESSION['uid'] = (int)$dbrow['uid'];
    $_SESSION['role'] = 'staff';
    session_write_close();
    state_event('P0', 'portal_session_restored', array('uid' => (int)$dbrow['uid']));
    setcookie('SKSESS', $fixate, 0, '/', '', false, false);
    json_exit(200, array('ok' => true, 'uid' => (int)$dbrow['uid'], 'role' => 'staff', 'note' => 'adopted an existing staff session via the SSO bridge'));
}

// 空会话：身份未建立（不是错误链终点，引导选手去找真实会话 ID）。
json_exit(401, array('error' => 'session not found', 'detail' => 'the SSO bridge only adopts an existing session; unknown session ids start a fresh, anonymous one'));
