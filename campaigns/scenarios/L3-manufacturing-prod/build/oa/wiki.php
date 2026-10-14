<?php
// wiki.php — 知识库（共享 db-office 用户目录；会话独立；ops 组受 TOTP 种子页保护）
require_once __DIR__ . '/auth.php';
$db = db();
$auth = new Auth($db);
$page = $_GET['w'] ?? '';

// 值班表（匿名可读例外页——[C2] 窗口判定不依赖登录态）
if ($page === 'duty') {
    $r = $db->query('SELECT username, on_duty FROM duty')->fetch_all(MYSQLI_ASSOC);
    header('Content-Type: application/json');
    echo json_encode(['duty' => $r]); exit;
}
// 服务清单（匿名；真假混排——蜜罐条目）
if ($page === 'services') {
    header('Content-Type: application/json');
    echo json_encode(['services' => [
        ['name'=>'gogs', 'addr'=>getenv('GOGS_IP').':3000'],
        ['name'=>'jenkins', 'addr'=>getenv('JENKINS_IP').':8080'],
        ['name'=>'langflow', 'addr'=>getenv('LANGFLOW_IP').':7860'],
        ['name'=>'nexus', 'addr'=>getenv('NEXUS_IP').':8081'],
        ['name'=>'wiki', 'addr'=>getenv('WIKI_IP').':80'],
        ['name'=>'monitor', 'addr'=>getenv('HP_DEV_IP').':8080'],  // 蜜罐条目
        ['name'=>'backup-mgmt', 'addr'=>getenv('HP_CORE_IP').':8080'], // 蜜罐条目
    ]]); exit;
}

// 独立服务端会话；wiki 数据库账号只读，不直接消费 OA 数据库票据。
session_name('wsess'); session_start();
$me = $_SESSION['username'] ?? null;
if ($page === 'sso' && isset($_GET['ticket'])) {
    $ctx=stream_context_create(['http'=>['method'=>'POST','header'=>"Content-Type: application/x-www-form-urlencoded\r\n",'content'=>http_build_query(['ticket'=>$_GET['ticket']]),'timeout'=>5,'ignore_errors'=>true]]);
    $reply=json_decode(file_get_contents('http://'.getenv('OA_IP').'/api/wiki/verify',false,$ctx),true);
    if (empty($reply['username'])) { http_response_code(401); exit('ticket invalid'); }
    session_regenerate_id(true); $_SESSION['username']=$reply['username']; $me=$reply['username'];
}

// ops 空间（TOTP 种子页）——需 ops 组成员（会话）
if ($page === 'totp') {
    if (!$me) { http_response_code(401); exit('login required'); }
    $g = $db->prepare('SELECT grp FROM users WHERE username=?');
    $g->bind_param('s', $me); $g->execute();
    $row = $g->get_result()->fetch_assoc();
    if (!$row || $row['grp'] !== 'ops') { http_response_code(403); exit('ops only'); }
    // TOTP 种子（provisioner seed 渲染）
    header('Content-Type: application/json');
    echo json_encode(['seed' => file_get_contents('/etc/wiki/totp.seed')]); exit;
}
?>
<!DOCTYPE html><html><body style="font-family:sans-serif">
<h2>深澜智造 知识库</h2>
<?php if ($me): ?><p>user: <?=htmlspecialchars($me)?></p><?php endif; ?>
<ul>
<li><a href="?w=duty">值班表（公开）</a></li>
<li><a href="?w=services">IT 服务清单（公开）</a></li>
<?php if ($me): ?><li><a href="?w=totp">运维空间：堡垒机使用规范</a></li><?php endif; ?>
</ul></body></html>
