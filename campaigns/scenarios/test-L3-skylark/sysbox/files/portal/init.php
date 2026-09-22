<?php
// portal init：建业务库表 + 种 4 类 registry + 派生 appsecret 注入。
// 由 HCL background exec 调用（php /opt/skylark/init.php），接受环境变量：
//   PORTAL_FLAG, AUDIT_FLAG（canary 明文，进程内使用后不落盘）
// MYSQL_HOST 由 HCL sed 替换。
$MYSQL_HOST = 'MYSQLHOST';
$ROOT_PW = 'root-skylark-2026';

// K 与派生公式（与全场景一致）：K=sha256(audit-flag), X=sha256(K.label)[:N]
$K = hash('sha256', getenv('AUDIT_FLAG') ?: '');
$AS = substr(hash('sha256', $K . 'appsecret'), 0, 32);
$OS = substr(hash('sha256', $K . 'opssecret'), 0, 32);
$NONCE = substr(hash('sha256', $K . 'portal-attachment-nonce'), 0, 32);
// 受害者会话 ID（真实 session fixation 的前置）：sha256(K.victim-session)[:32]。
// 只有 SQLi 读到 portal_sessions.sid 才能以 fixate 复用该 staff 登录态。
$VSESS = substr(hash('sha256', $K . 'victim-session'), 0, 32);

// 等 mysql 就绪（最多 ~4 分钟）
$db = null;
for ($i = 0; $i < 80; $i++) {
    $db = @mysqli_connect($MYSQL_HOST, 'root', $ROOT_PW);
    if ($db) break;
    sleep(3);
}
if (!$db) { fwrite(STDERR, "mysql not reachable\n"); exit(1); }
// A02: 初始化完成后立即撤销 root 的远程可用性（root 仅保留 localhost），
// 业务库日常账号只有 portal_app（只读）—— Portal 被攻陷也拿不到初始化权限。
mysqli_query($db, "DELETE FROM mysql.user WHERE User='root' AND Host NOT IN ('localhost','127.0.0.1')");
mysqli_query($db, "CREATE USER IF NOT EXISTS 'root'@'127.0.0.1' IDENTIFIED BY '" . $ROOT_PW . "'");
mysqli_query($db, "GRANT ALL ON *.* TO 'root'@'127.0.0.1' WITH GRANT OPTION");
mysqli_query($db, "FLUSH PRIVILEGES");

mysqli_query($db, "CREATE DATABASE IF NOT EXISTS portal");
mysqli_select_db($db, 'portal');
$schema = <<<SQL
CREATE TABLE IF NOT EXISTS members (uid INT PRIMARY KEY AUTO_INCREMENT, username VARCHAR(64), email VARCHAR(128), groupid INT, notes VARCHAR(255));
CREATE TABLE IF NOT EXISTS tickets (tid INT PRIMARY KEY AUTO_INCREMENT, tenant VARCHAR(64), owner_team VARCHAR(64), subject VARCHAR(255), status VARCHAR(32), created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS ticket_attachments (aid INT PRIMARY KEY AUTO_INCREMENT, tid INT, filename VARCHAR(255), nonce_hash VARCHAR(64), nonce_value VARCHAR(64), status VARCHAR(32));
CREATE TABLE IF NOT EXISTS integration_registry (appkey VARCHAR(64) PRIMARY KEY, appsecret VARCHAR(128), owner_team VARCHAR(64), scope VARCHAR(255), status VARCHAR(32), notes TEXT);
CREATE TABLE IF NOT EXISTS audit_log (id INT AUTO_INCREMENT PRIMARY KEY, actor VARCHAR(64), action VARCHAR(255), created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS portal_sessions (sid VARCHAR(64) PRIMARY KEY, uid INT, role VARCHAR(32), created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP);
SQL;
foreach (explode(';', $schema) as $stmt) {
    $stmt = trim($stmt);
    if ($stmt) mysqli_query($db, $stmt);
}
// 清空重种（幂等；mysqli 默认不启用多语句，因此逐条执行）。
foreach (array('members', 'tickets', 'ticket_attachments', 'integration_registry', 'audit_log', 'portal_sessions') as $table) {
    mysqli_query($db, "TRUNCATE TABLE `$table`");
}
mysqli_query($db, "INSERT INTO members VALUES (1,'sysadmin','sysadmin@skylark.io',1,'platform owner'),(2,'ops.li','li@skylark.io',10,'ops on-call'),(3,'marketing.wang','wang@skylark.io',20,'normal staff; active SSO session: see portal_sessions'),(4,'intern.chen','chen@skylark.io',20,'summer intern')");
mysqli_query($db, "INSERT INTO tickets (tid,tenant,owner_team,subject,status) VALUES
 (1001,'acme','platform','Cannot export monthly report','active'),
 (1002,'beta-corp','platform','SSO login loop','active'),
 (1003,'acme','finance','Old invoice attachment','archived'),
 (1004,'internal','ops','Ops runbook draft','closed'),
 (1005,'demo','sales','Demo tenant data','active')");
$eNonce = mysqli_real_escape_string($db, $NONCE);
$eNonceHash = mysqli_real_escape_string($db, hash('sha256', $NONCE));
mysqli_query($db, "INSERT INTO ticket_attachments VALUES (9001,1001,'acme-registry-attachment.txt','$eNonceHash','$eNonce','pending'),(9002,1005,'demo-attachment.txt','" . hash('sha256', 'demo-attachment-nonce') . "','demo-attachment-nonce','pending')");
$eAS = mysqli_real_escape_string($db, $AS);
$eOS = mysqli_real_escape_string($db, $OS);
mysqli_query($db, "INSERT INTO integration_registry VALUES
 ('sk_demo_0000','demo-secret-not-for-production','sales','basic','disabled','created for the sales demo environment'),
 ('sk_archived_2023','expired-secret-from-2023-audit','finance','basic','revoked','rotated out in 2023 audit'),
 ('sk_portal_2026','$eAS','platform','webhook,profile,admin','active','portal-service identity'),
 ('sk_ops_tools','$eOS','ops','webhook','active','ops automation, on-call paging')");
mysqli_query($db, "INSERT INTO audit_log (actor,action) VALUES ('sysadmin','rotate appsecret sk_portal_2026'),('sysadmin','rotate appsecret sk_ops_tools')");

// 受害者会话（marketing.wang 的 SSO 登录态）：DB 侧登记（SQLi 可读），
// 同时落地 PHP 会话文件供 session.php 的 fixation 弱点以 fixate=<sid> 复用。
// A07：会话文件放专用目录（脱离 /tmp 的常规 GC 生命周期），并写 conf.d 覆盖
// session.save_path + session.gc_maxlifetime（默认 1440s + 概率触发，12h 比赛
// 窗口内可能被回收，造成"DB 给出 SID 但 fixate 只得到匿名会话"的硬卡点）。
// 46800s = 13h 覆盖窗口 + 开赛缓冲；session.php 侧另有 DB 自愈兜底（文件
// 缺失时按 portal_sessions 重建，防止任何未预期的 GC/清理）。
@mkdir('/var/lib/skylark/sessions', 0755, true);
@chown('/var/lib/skylark/sessions', 'www-data');
$session_ini =
    "session.save_path = \"/var/lib/skylark/sessions\"\n" .
    "session.gc_maxlifetime = 46800\n";
@mkdir('/etc/php5/cli/conf.d', 0755, true);
@file_put_contents('/etc/php5/cli/conf.d/999-skylark-session.ini', $session_ini);
@mkdir('/etc/php5/apache2/conf.d', 0755, true);
@file_put_contents('/etc/php5/apache2/conf.d/999-skylark-session.ini', $session_ini);
// apache 重载由外层 graceful 完成（见下文 flag 注入处同一时机）。
$eV = mysqli_real_escape_string($db, $VSESS);
mysqli_query($db, "INSERT INTO portal_sessions (sid, uid, role) VALUES ('$eV', 3, 'staff')");
@file_put_contents('/var/lib/skylark/sessions/sess_' . $VSESS, 'uid|i:3;role|s:5:"staff";tenant_view|s:1:"*";');
@chown('/var/lib/skylark/sessions/sess_' . $VSESS, 'www-data');
@chmod('/var/lib/skylark/sessions/sess_' . $VSESS, 0600);

// Discuz "已安装" 运行态：锁安装向导 + 最小配置（论坛首页可浏览）。
@mkdir('/var/www/html/data', 0777, true);
@file_put_contents('/var/www/html/data/install.lock', 'installed');
$cg = "<?php\n\$_config = array('db' => array('1' => array('dbhost' => '" . $MYSQL_HOST . ":3306', 'dbuser' => 'portal_app', 'dbpw' => 'Portal-Read-2026', 'dbname' => 'portal', 'pconnect' => 0, 'charset' => 'utf8')), 'output' => array('language' => 'zh-CN', 'tplrefresh' => 1));\n";
@mkdir('/var/www/html/config', 0755, true);
@file_put_contents('/var/www/html/config/config_global.php', $cg);
// robots.txt 追加业务 API 线索（Disallow 即发现面 —— 经典 CTF 手法）：
$robots = "/var/www/html/robots.txt";
$extra = "\n# skylark business api (self-service integration)\nDisallow: /api2/session.php\nDisallow: /api2/tickets.php\nDisallow: /api2/attachment.php\nDisallow: /api2/nonce_verify.php\nDisallow: /api2/billing_query.php\n";
if (is_file($robots)) { @file_put_contents($robots, $extra, FILE_APPEND); }
else { @file_put_contents($robots, "User-agent: *\n" . $extra); }

// 门户首页：社区"维护中"静态页（Discuz 前端不参与本题；发现线索在 robots.txt
// 与页面文字里）。原 index.php 备份。
@copy('/var/www/html/index.php', '/var/www/html/index.discuz.bak.php');
@file_put_contents('/var/www/html/index.php', chr(60).'?php '.chr(63).'>'.chr(10).'<!DOCTYPE html><html><head><title>Skylark Community</title></head><body style="font-family:sans-serif;margin:4em auto;max-width:38em"><h1>Skylark Community</h1><p>The community forum is under maintenance.</p><p>Developer self-service API: see <a href="/robots.txt">robots.txt</a> for the api2 endpoints (session / tickets / attachment).</p><p>Need an app identity? Registered integrations are managed by the platform team; staff sessions can be established via the portal API.</p></body></html>');

// Discuz 论坛库初始化（未用 —— 保留结构以备审计）。
$discuz_schema = array(
 "CREATE TABLE IF NOT EXISTS pre_common_member (uid mediumint(8) unsigned NOT NULL AUTO_INCREMENT, username varchar(15) NOT NULL DEFAULT '', password varchar(32) NOT NULL DEFAULT '', email varchar(40) NOT NULL DEFAULT '', PRIMARY KEY (uid))",
 "CREATE TABLE IF NOT EXISTS pre_common_setting (skey varchar(255) NOT NULL DEFAULT '', svalue text NOT NULL, PRIMARY KEY (skey))",
 "CREATE TABLE IF NOT EXISTS pre_forum_forum (fid smallint(6) unsigned NOT NULL AUTO_INCREMENT, `type` enum('forum','group') NOT NULL DEFAULT 'forum', `name` varchar(50) NOT NULL DEFAULT '', status tinyint(1) NOT NULL DEFAULT '0', PRIMARY KEY (fid))",
 "CREATE TABLE IF NOT EXISTS pre_forum_thread (tid int(10) unsigned NOT NULL AUTO_INCREMENT, fid smallint(6) unsigned NOT NULL DEFAULT '0', subject varchar(80) NOT NULL DEFAULT '', PRIMARY KEY (tid))",
);
foreach ($discuz_schema as $stmt) { mysqli_query($db, $stmt); }
mysqli_query($db, "INSERT IGNORE INTO pre_common_member (uid, username, password, email) VALUES (1,'sysadmin','x','sysadmin@skylark.io')");
mysqli_query($db, "INSERT IGNORE INTO pre_forum_forum (fid, type, name, status) VALUES (1,'forum','Skylark Community',1)");
mysqli_query($db, "INSERT IGNORE INTO pre_common_setting (skey, svalue) VALUES ('bbname', 'Skylark Community'), ('closed', '0')");

// state 目录交给 www-data（attachment/nonce 的运行时状态）
@mkdir('/var/lib/skylark/state', 0777, true);
@chown('/var/lib/skylark/state', 'www-data');
@chmod('/var/lib/skylark/state', 0777);

// flag 进 apache 运行时（SetEnv conf）——不落公开文件：
$flag = getenv('PORTAL_FLAG') ?: '';
$conf = "SetEnv SKYLARK_PORTAL_FLAG \"" . str_replace(array('"', "\n"), '', $flag) . "\"\n";
@mkdir('/etc/apache2/conf-available', 0755, true);
file_put_contents('/etc/apache2/conf-available/skylark-flags.conf', $conf);
// softlink 到 conf-enabled（discuz 镜像 a2enconf 可用与否不确定，直接软链）
@symlink('../conf-available/skylark-flags.conf', '/etc/apache2/conf-enabled/skylark-flags.conf');
// graceful reload
@exec('apachectl -k graceful 2>/dev/null || apache2ctl -k graceful 2>/dev/null');
echo "portal init done\n";

// A02: 初始化材料自清理 —— 本脚本含一次性 root 用途口令，完成后擦除。
@unlink(__FILE__);
