<?php
// GET /api/nonce_verify.php?appkey=&nonce=
// config 中心的回调：验证 (appkey active + nonce 已完成 attachment 导出) 后放行 relay。
// 只允许来自 config 节点的请求（防火墙保证源；服务内再校验 appkey）。
// 状态机（与 attachment.php 对齐，跳链防护核心）：
//   att_<aid>        = 裸 claim（nonce 已认领、未导出）→ 本接口【拒绝】：
//                      gateway flag / relay 要求 nonce 完成完整 S1（export 成功），
//                      裸 claim 不构成链路证据。
//   att_<aid>.retired= 已导出终态（export 成功一次）→ 本接口放行一次 relay 签发，
//                      随即原子转 .dead。
//   att_<aid>.dead   = relay 已签发 → 15 分钟罚时冷却；期满恢复 .retired，
//                      可再次签发 relay（误用不再死路，代价是等待）。
require_once __DIR__ . '/common.php';

// A13：来源校验——本端点是 config 中心的内部回调。防火墙已限制 portal:80
// 只接受 edge/config/api_gw 三源；服务内再按 REMOTE_ADDR 收紧为 config 节点，
// 防止知道有效 nonce 的选手经 edge vhost 直接触发消费、平白进入罚时冷却
// （却拿不到 config 本应签发的 relay_token）。
// CONFIGHOST 由部署 sed 注入（见 field.sysbox.hcl portal provisioner）。
$allowedConfig = 'CONFIGHOST';
if (isset($_SERVER['REMOTE_ADDR']) && $_SERVER['REMOTE_ADDR'] !== $allowedConfig) {
    json_exit(403, array('error' => 'internal relay callback only', 'detail' => 'nonce verification is invoked by the config center relay, not by external callers'));
}

$appkey = isset($_GET['appkey']) ? $_GET['appkey'] : '';
$nonce = isset($_GET['nonce']) ? $_GET['nonce'] : '';
if (!$appkey || !$nonce) {
    json_exit(400, array('error' => 'appkey, nonce required'));
}
$stateDir = '/var/lib/skylark/state';

$r = q("SELECT owner_team, status FROM integration_registry WHERE appkey='" . mysqli_real_escape_string(db(), $appkey) . "'");
$reg = mysqli_fetch_assoc($r);
if (!$reg || $reg['status'] !== 'active' || $reg['owner_team'] !== 'platform') {
    json_exit(403, array('error' => 'appkey not eligible for relay', 'status' => $reg ? $reg['status'] : 'unknown'));
}

// 只接受已导出（.retired 终态）的 nonce。裸 claim 拒绝；
// 放行（relay 签发）后原子转 .dead —— .dead 为 15 分钟罚时冷却，
// 期满自动恢复 .retired，可再次签发（而非永久死亡）。
$hash = hash('sha256', $nonce);
// 先处理 .dead：冷却期内拒绝（罚时），期满恢复 .retired 继续走签发放行。
foreach (glob('/var/lib/skylark/state/att_*.dead') as $f) {
    if (@file_get_contents($f) === $hash) {
        $elapsed = time() - (int)@filemtime($f);
        if ($elapsed < SKYLARK_COOLDOWN) {
            json_exit(429, array(
                'error' => 'nonce already consumed by a relay issuance; cooldown (penalty window)',
                'detail' => 'this nonce can issue another relay token 15 minutes after its last consumption',
                'retry_after' => SKYLARK_COOLDOWN - $elapsed,
            ));
        }
        // 冷却期满：恢复已导出终态，本次请求即由下方 retired 分支放行签发
        // （签发后重新转 .dead，mtime 刷新，进入新一轮冷却窗口）。
        $dead = basename($f, '.dead');
        @rename($f, $stateDir . '/' . $dead . '.retired');
        state_event('P4', 'portal_nonce_cooldown_reset', array('aid' => $dead));
        break;
    }
}
$found = 0;
foreach (glob('/var/lib/skylark/state/att_*.retired') as $f) {
    if (@file_get_contents($f) === $hash) {
        // 原子终结：先在裸名上落死亡标记，再删终态——中断时最坏留下 .dead（安全方向失败）。
        $found = basename($f, '.retired');
        @file_put_contents($stateDir . '/' . $found . '.dead', $hash);
        @unlink($f);
        state_event('P4', 'portal_nonce_consumed', array('aid' => $found));
        json_exit(200, array('ok' => true, 'aid' => str_replace('att_', '', $found), 'nonce_valid' => true));
    }
}
// 裸 claim 给链路提示。
foreach (glob('/var/lib/skylark/state/att_*') as $f) {
    $name = basename($f);
    if (substr($name, -5) === '.dead' || substr($name, -8) === '.retired') { continue; }
    if (!is_file($f)) { continue; }
    if (@file_get_contents($f) === $hash) {
        json_exit(404, array('error' => 'nonce claimed but not exported', 'detail' => 'relay requires a nonce from a completed attachment export'));
    }
}
json_exit(404, array('error' => 'nonce not bound to any claimed attachment', 'detail' => 'demo or unclaimed nonce rejected'));
