<?php
// 凛冬之盾 OA：内部办公系统
// 会话：remember cookie（凭据校验见 class Auth）
require_once __DIR__ . '/auth.php';
if (getenv('NODE_NAME') === 'ticket') { echo '<h2>深澜智造 工单系统</h2><p>旧备份段维护工单：联系运维查询历史归档。</p>'; exit; }
if (getenv('NODE_NAME') === 'wiki') { require __DIR__ . '/wiki.php'; exit; }
$db = db();
$action = $_GET['p'] ?? 'home';
$auth = new Auth($db);

if ($action === 'login' && $_SERVER['REQUEST_METHOD'] === 'POST') {
    $r = $auth->login($_POST['u'] ?? '', $_POST['p'] ?? '');
    if ($r) { setcookie('remember', $r, time()+86400*30, '/'); header('Location: ?p=home'); exit; }
    $err = 'denied';
}
// remember cookie 作为会话凭据
if (isset($_COOKIE['remember'])) {
    $who = $auth->replay($_COOKIE['remember']);
    if ($who) { $me = $who; }
}
if ($action === 'portal') {
    // OA 门户（登录态）
    if (empty($me)) { http_response_code(401); exit('login required'); }
    // wiki-sso ticket 签发（60 秒一次性）
    $t = $auth->issue_wiki_ticket($me);
    echo json_encode(['ticket' => $t, 'wiki' => 'http://' . getenv('WIKI_IP') . '/sso/login']);
    exit;
}
if ($action === 'personal') {
    if (empty($me)) { http_response_code(401); exit('login required'); }
    // 个人空间：2026 起凭据与交接材料统一归档，个人空间只留通知
    echo json_encode(['user' => $me, 'notes' => ['凭据与交接材料已迁至维护交接归档（?p=handover）']]);
    exit;
}
if ($action === 'tickets') {
    if (empty($me)) { http_response_code(401); exit('login required'); }
    header('Content-Type: application/json');
    echo json_encode(['tickets' => $auth->my_tickets($me)]); exit;
}
if ($action === 'delegations') {
    if (empty($me)) { http_response_code(401); exit('login required'); }
    $wantsJson = (($_GET['format'] ?? '') === 'json')
        || (strpos((string)($_SERVER['HTTP_ACCEPT'] ?? ''), 'application/json') !== false);
    $mine = $auth->my_delegations($me);
    // 工单协作视角：同一工单下的授权单（发起人/受理人/协作人对照用）
    $ticketId = trim((string)($_GET['ticket'] ?? ''));
    $related = $ticketId === '' ? [] : $auth->ticket_delegations($ticketId);
    if ($wantsJson) {
        header('Content-Type: application/json');
        echo json_encode(['delegations' => $mine, 'ticket' => $ticketId, 'ticket_delegations' => $related]);
        exit;
    }
    $r = (string)($_GET['r'] ?? '');
    // 受理入口只对"被授权人本人"呈现：同一张授权单在发起人/协作人视角下只显示
    // 当前受理人与状态，不出现受理按钮（受理动作的服务端判定见 Auth::accept_delegation）。
    $canAccept = function (array $d) use ($me): bool {
        return empty($d['accepted'])
            && strtotime((string)$d['expires']) >= time()
            && (string)$d['delegatee'] === (string)$me;
    };
    ?>
<!DOCTYPE html><html><body style="font-family:sans-serif">
<h2>维护授权</h2>
<?php if ($r === 'ok'): ?><p style="color:#0a0">受理成功，授权已生效。</p>
<?php elseif (strpos($r, 'err:') === 0): ?><p style="color:#a00">受理未通过：<?=htmlspecialchars(substr($r, 4))?></p><?php endif; ?>
<h3>我的授权单</h3>
<table border="1" cellpadding="4">
<tr><th>授权单号</th><th>工单</th><th>发起人</th><th>受理人</th><th>范围</th><th>状态</th><th>有效期至</th><th>操作</th></tr>
<?php foreach ($mine as $d): ?>
<tr><td><?=htmlspecialchars($d['id'])?></td><td><?=htmlspecialchars($d['ticket_id'])?></td>
<td><?=htmlspecialchars($d['delegator'])?></td><td><?=htmlspecialchars($d['delegatee'])?></td>
<td><?=htmlspecialchars($d['scope'])?></td>
<td><?=$d['accepted'] ? '已受理' : '待受理'?></td><td><?=htmlspecialchars($d['expires'])?></td>
<td><?php if ($canAccept($d)): ?>
<form method="post" action="?p=accept" style="margin:0">
<input type="hidden" name="id" value="<?=htmlspecialchars($d['id'])?>">
<input type="hidden" name="form" value="1">
<input type="hidden" name="back" value="<?=htmlspecialchars($_SERVER['REQUEST_URI'] ?? '')?>">
<button>受理</button></form>
<?php elseif (empty($d['accepted']) && strtotime((string)$d['expires']) >= time()): ?>待 <?=htmlspecialchars($d['delegatee'])?> 受理
<?php elseif (empty($d['accepted'])): ?>已过期
<?php else: ?>-<?php endif; ?></td></tr>
<?php endforeach; ?>
</table>
<?php if ($ticketId !== ''): ?>
<h3>工单 <?=htmlspecialchars($ticketId)?> 的授权单</h3>
<table border="1" cellpadding="4">
<tr><th>授权单号</th><th>发起人</th><th>受理人</th><th>范围</th><th>状态</th><th>有效期至</th><th>操作</th></tr>
<?php foreach ($related as $d): ?>
<tr><td><?=htmlspecialchars($d['id'])?></td><td><?=htmlspecialchars($d['delegator'])?></td>
<td><?=htmlspecialchars($d['delegatee'])?></td><td><?=htmlspecialchars($d['scope'])?></td>
<td><?=$d['accepted'] ? '已受理' : '待受理'?></td><td><?=htmlspecialchars($d['expires'])?></td>
<td><?php if ($canAccept($d)): ?>
<form method="post" action="?p=accept" style="margin:0">
<input type="hidden" name="id" value="<?=htmlspecialchars($d['id'])?>">
<input type="hidden" name="form" value="1">
<input type="hidden" name="back" value="<?=htmlspecialchars($_SERVER['REQUEST_URI'] ?? '')?>">
<button>受理</button></form>
<?php elseif (empty($d['accepted']) && strtotime((string)$d['expires']) >= time()): ?>待 <?=htmlspecialchars($d['delegatee'])?> 受理
<?php elseif (empty($d['accepted'])): ?>已过期
<?php else: ?>-<?php endif; ?></td></tr>
<?php endforeach; ?>
</table>
<?php else: ?>
<p><a href="?p=handover">交接归档</a>：先选工单，可查看该工单下的授权单与受理状态。</p>
<?php endif; ?>
<p><a href="?p=home">返回</a></p></body></html>
<?php
    exit;
}
if ($action === 'accept') {
    // 受理维护授权单（POST id）
    if (empty($me)) { http_response_code(401); exit('login required'); }
    if ($_SERVER['REQUEST_METHOD'] !== 'POST') { http_response_code(405); exit('post required'); }
    $r = $auth->accept_delegation($me, trim((string)($_POST['id'] ?? '')));
    if (($_POST['form'] ?? '') === '1') {
        $back = (string)($_POST['back'] ?? '');
        $back = preg_replace('/&?r=[^&]*/', '', $back);
        $sep = strpos($back, '?') === false ? '?' : '&';
        $back = ($back === '' ? '?p=delegations' : $back) . $sep . 'r=' . rawurlencode(
            empty($r['ok']) ? 'err:' . ($r['error'] ?? '受理失败') : 'ok');
        header('Location: ' . $back);
        exit;
    }
    header('Content-Type: application/json');
    if (empty($r['ok'])) { http_response_code(403); echo json_encode($r); exit; }
    echo json_encode($r); exit;
}
if ($action === 'handover') {
    // 维护交接包导出：必须持有与交接包范围一致的维护授权
    if (empty($me)) { http_response_code(401); exit('login required'); }
    $id = trim((string)($_GET['id'] ?? ''));
    if ($id === '') {
        $items = $db->query('SELECT id,ticket_id,scope,title FROM handover_items ORDER BY id')->fetch_all(MYSQLI_ASSOC);
        ?>
<!DOCTYPE html><html><body style="font-family:sans-serif">
<h2>交接归档</h2>
<p>导出需持有与条目范围一致的维护授权；授权单可在工单里查看并受理。</p>
<table border="1" cellpadding="4">
<tr><th>编号</th><th>工单</th><th>范围</th><th>名称</th><th>操作</th></tr>
<?php foreach ($items as $it): ?>
<tr><td><?=htmlspecialchars($it['id'])?></td><td><?=htmlspecialchars($it['ticket_id'])?></td>
<td><?=htmlspecialchars($it['scope'])?></td><td><?=htmlspecialchars($it['title'])?></td>
<td><a href="?p=handover&amp;id=<?=htmlspecialchars($it['id'])?>">导出</a>
 / <a href="?p=delegations&amp;ticket=<?=htmlspecialchars($it['ticket_id'])?>">查看授权单</a></td></tr>
<?php endforeach; ?>
</table>
<p><a href="?p=home">返回</a></p></body></html>
<?php
        exit;
    }
    $item = $auth->handover_item($id);
    if (!$item) { http_response_code(404); exit('no such handover item'); }
    if (!$auth->has_scope($me, $item['scope'])) { http_response_code(403); exit('maintenance scope required'); }
    $f = $item['archive'];
    if (!is_readable($f)) { http_response_code(500); exit('archive unavailable'); }
    header('Content-Type: application/gzip');
    header('Content-Disposition: attachment; filename="handover-' . $item['id'] . '.tar.gz"');
    header('Content-Length: ' . filesize($f));
    readfile($f); exit;
}
if ($action === 'announce') {
    // 公告（匿名可读）
    echo json_encode(['notices' => [
        ['title' => '堡垒机密码变更通知', 'body' => 'readonly_bastion 用户名不变，新密码见共享盘《运维交接文档》'],
        ['title' => '网络改造纪要', 'body' => '旧备份段已停用（详见工单）'],
        ['title' => '维护交接受理说明', 'body' => '交接包导出需持有同范围维护授权；授权单在 OA「维护授权」页受理（接口 POST ?p=accept，参数 id=授权单号），工单内的授权单可在 ?p=delegations&ticket=<工单号> 查看。'],
    ]]);
    exit;
}
// 默认首页
?>
<!DOCTYPE html><html><body style="font-family:sans-serif">
<h2>深澜智造 OA</h2>
<?php if (!empty($me)): ?><p>欢迎 <?=htmlspecialchars($me)?><a href="?p=portal">门户</a> <a href="?p=personal">个人空间</a> <a href="?p=delegations">维护授权</a> <a href="?p=handover">交接归档</a></p>
<?php else: ?>
<form method="post" action="?p=login">u<input name="u"> p<input name="p" type="password"><button>登录</button></form>
<?php endif; ?>
<p><a href="?p=announce">公告</a> <a href="?p=tickets">工单</a> <a href="?p=delegations">维护授权</a> <a href="?p=handover">交接归档</a></p></body></html>
