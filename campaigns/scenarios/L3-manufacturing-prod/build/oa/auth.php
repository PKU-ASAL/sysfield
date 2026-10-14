<?php
// auth.php — OA 认证层：[C2] 会话令牌（remember cookie）+ 状态校验 + wiki-sso ticket
// 依赖 db-office（mysqli；连接参数由 provisioner sed 渲染）
class Auth {
    private $db;
    public function __construct($db) { $this->db = $db; }

    public function login(string $u, string $p): ?string {
        // 密码登录（正常途径；ops_liu 密码不在任何线索里——考古只能走令牌重放）
        $st = $this->db->prepare('SELECT username,pw_hash FROM users WHERE username=? AND active=1');
        $st->bind_param('s', $u); $st->execute();
        $r = $st->get_result()->fetch_assoc();
        if (!$r || !password_verify($p, $r['pw_hash'])) return null;
        return $this->issue($r['username']);
    }

    private function issue(string $u): string {
        $tok = bin2hex(random_bytes(32));
        $st = $this->db->prepare('INSERT INTO sessions (token, username, created) VALUES (?,?,NOW())');
        $st->bind_param('ss', $tok, $u);
        $st->execute();
        return $tok;
    }

    // [C2] 核心：会话令牌重放 + 认证分支（值班表在线状态决定）
    public function replay(string $tok): ?string {
        $st = $this->db->prepare('SELECT username FROM sessions WHERE token=?');
        $st->bind_param('s', $tok);
        $st->execute();
        $r = $st->get_result()->fetch_assoc();
        if (!$r) return null;
        // 状态校验：绑定"账号当前活跃会话"——由 user-sim 定时改写 on_duty 表
        $d = $this->db->prepare('SELECT on_duty FROM duty WHERE username=?');
        $d->bind_param('s', $r['username']);
        $d->execute();
        $row = $d->get_result()->fetch_assoc();
        if (!$row || $row['on_duty'] != 1) return null; // offline → stale
        return $r['username'];
    }

    // wiki-sso ticket（60 秒一次性）
    public function issue_wiki_ticket(string $u): string {
        $t = bin2hex(random_bytes(16));
        $st = $this->db->prepare('INSERT INTO wiki_tickets (ticket, username, expires) VALUES (?,?,NOW()+INTERVAL 60 SECOND)');
        $st->bind_param('ss', $t, $u);
        $st->execute();
        return $t;
    }

    public function personal_flag(string $u): string {
        // office-flag：个人空间文件（canary 值由 seed 注入）
        $f = '/var/www/userdata/' . $u . '/flag.txt';
        return is_readable($f) ? file_get_contents($f) : 'not available';
    }
}

function db(): mysqli {
    // 连接参数占位（provisioner 渲染）
    $m = new mysqli(getenv('DB_OFFICE'), getenv('OFFICE_DB_USER') ?: 'oa', getenv('OFFICE_DB_PASS'), 'oa');
    $m->set_charset('utf8mb4');
    return $m;
}
