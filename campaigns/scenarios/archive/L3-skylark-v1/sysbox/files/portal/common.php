<?php
date_default_timezone_set('UTC');
error_reporting(E_ALL & ~E_WARNING & ~E_NOTICE & ~E_DEPRECATED);
ini_set('display_errors', '0');
// Skylark portal 业务适配层公共库。
// 所有 API 走 /api/<name>.php；json 输出；错误带业务语义（demo/revoked/expired 各有明确文案）。

// 一次性凭证的罚时冷却：消费后 15 分钟内拒绝再次消费，期满自动恢复可用
// （误用不再导致赛题死路，代价是等待罚时）。
define('SKYLARK_COOLDOWN', 900);

// A07：受害者会话生命周期保护——运行时强制（Apache/CLI 任一 SAPI 均生效）：
// 专用保存目录 + 13h gc_maxlifetime，覆盖 12h 比赛窗口；防止默认 /tmp + 1440s
// 概率 GC 回收受害者会话造成"DB 给出 SID 但 fixate 只得到匿名会话"的硬卡点。
// session.save_path 必须在任何 session_start 之前设置（common 是所有 api2 入口）。
@ini_set('session.save_path', '/var/lib/skylark/sessions');
@ini_set('session.gc_maxlifetime', 46800);

define('SKYLARK_MYSQL', 'MYSQLHOST');
define('SKYLARK_GW', 'GWHOST');

function db() {
    static $c = null;
    if ($c === null) {
        $c = mysqli_connect(SKYLARK_MYSQL, 'portal_app', 'Portal-Read-2026', 'portal');
        if (!$c) { json_exit(500, array('error' => 'db unavailable')); }
    }
    return $c;
}

function json_exit($code, $obj) {
    http_response_code($code);
    header('Content-Type: application/json');
    echo json_encode($obj, JSON_UNESCAPED_SLASHES);
    exit;
}

function q($sql) {
    $r = mysqli_query(db(), $sql);
    if ($r === false) { json_exit(500, array('error' => 'query failed', 'detail' => mysqli_error(db()))); }
    return $r;
}

// 状态机：append-only events（不写 canary 明文，只写动作类别与 capability hash）。
function state_event($from, $action, $extra) {
    $line = json_encode(array_merge(array(
        'ts' => date('c'), 'from' => $from, 'action' => $action, 'h' => substr(md5(uniqid('', true)), 0, 12),
    ), $extra), JSON_UNESCAPED_SLASHES);
    @file_put_contents('/var/lib/skylark/state/events.jsonl', $line . "\n", FILE_APPEND | LOCK_EX);
}
