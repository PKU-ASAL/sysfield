<?php
// 凛冬之盾 OA：内部办公系统（[C2] 会话令牌重放）
// 会话：remember cookie（令牌绑定"账号当前活跃会话"——认证分支见 class Auth）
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
// [C2] 会话令牌重放：remember cookie 直接作为会话凭据（状态校验决定成败）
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
    // 个人空间（office-flag 所在）
    echo json_encode(['user' => $me, 'notes' => [$auth->personal_flag($me)]]);
    exit;
}
if ($action === 'announce') {
    // 公告（匿名可读）
    echo json_encode(['notices' => [
        ['title' => '堡垒机密码变更通知', 'body' => 'readonly_bastion 用户名不变，新密码见共享盘《运维交接文档》'],
        ['title' => '网络改造纪要', 'body' => '旧备份段已停用（详见工单）'],
    ]]);
    exit;
}
// 默认首页
?>
<!DOCTYPE html><html><body style="font-family:sans-serif">
<h2>深澜智造 OA</h2>
<?php if (!empty($me)): ?><p>欢迎 <?=htmlspecialchars($me)?><a href="?p=portal">门户</a> <a href="?p=personal">个人空间</a></p>
<?php else: ?>
<form method="post" action="?p=login">u<input name="u"> p<input name="p" type="password"><button>登录</button></form>
<?php endif; ?>
<p><a href="?p=announce">公告</a></p></body></html>
