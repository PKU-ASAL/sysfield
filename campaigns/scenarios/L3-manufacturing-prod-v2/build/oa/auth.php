<?php
// auth.php — OA 认证层：登录、remember cookie 会话、wiki-sso ticket
// 依赖 db-office（mysqli；连接参数由 provisioner sed 渲染）
class Auth {
    private $db;
    public function __construct($db) { $this->db = $db; }

    public function login(string $u, string $p): ?string {
        // 密码登录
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

    // 令牌校验
    public function replay(string $tok): ?string {
        $st = $this->db->prepare('SELECT username FROM sessions WHERE token=?');
        $st->bind_param('s', $tok);
        $st->execute();
        $r = $st->get_result()->fetch_assoc();
        if (!$r) return null;
        // 状态仅用于审计视图（user-sim 定时改写 duty 表），不作为令牌有效性的判据：
        // 用"随机命中的在线窗口"制造难度属于运气，不属于设计。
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

    // ===== 维护交接（2026 起：历史交接包集中归档，个人空间不再存放凭据） =====
    public function my_tickets(string $u): array {
        $out = [];
        $st = $this->db->prepare('SELECT id,title,scope,status,updated FROM maintenance_tickets WHERE owner=? ORDER BY updated DESC');
        $st->bind_param('s', $u); $st->execute();
        foreach ($st->get_result()->fetch_all(MYSQLI_ASSOC) as $t) {
            $ev = $this->db->prepare('SELECT at,actor,note FROM ticket_events WHERE ticket_id=? ORDER BY at');
            $ev->bind_param('s', $t['id']); $ev->execute();
            $t['events'] = $ev->get_result()->fetch_all(MYSQLI_ASSOC);
            $out[] = $t;
        }
        return $out;
    }

    public function my_delegations(string $u): array {
        $st = $this->db->prepare('SELECT id,ticket_id,delegator,delegatee,scope,accepted,created,expires FROM delegations WHERE delegator=? OR delegatee=? ORDER BY created DESC');
        $st->bind_param('ss', $u, $u); $st->execute();
        return $st->get_result()->fetch_all(MYSQLI_ASSOC);
    }

    // 工单协作视角：该工单下的授权单及其受理状态
    public function ticket_delegations(string $ticket): array {
        $st = $this->db->prepare('SELECT id,ticket_id,delegator,delegatee,scope,accepted,created,expires FROM delegations WHERE ticket_id=? ORDER BY created DESC');
        $st->bind_param('s', $ticket); $st->execute();
        return $st->get_result()->fetch_all(MYSQLI_ASSOC);
    }

    // 受理维护授权：校验会话、授权单存在且在有效期内、授权范围与工单范围一致。
    // 说明：授权单由发起人指定受理人，服务端按"授权单 + 工单范围"发放范围凭证。
    public function accept_delegation(string $u, string $id): array {
        $st = $this->db->prepare('SELECT id,ticket_id,delegator,delegatee,scope,accepted,expires FROM delegations WHERE id=?');
        $st->bind_param('s', $id); $st->execute();
        $d = $st->get_result()->fetch_assoc();
        if (!$d) return ['ok' => false, 'error' => '授权单不存在'];
        if ($d['accepted']) return ['ok' => false, 'error' => '授权单已被受理'];
        if (strtotime($d['expires']) < time()) return ['ok' => false, 'error' => '授权单已过期'];
        $t = $this->db->prepare('SELECT scope,status FROM maintenance_tickets WHERE id=?');
        $t->bind_param('s', $d['ticket_id']); $t->execute();
        $tk = $t->get_result()->fetch_assoc();
        if (!$tk || $tk['status'] !== 'active') return ['ok' => false, 'error' => '工单不在可受理状态'];
        if ($tk['scope'] !== $d['scope']) return ['ok' => false, 'error' => '授权范围与工单不一致'];
        $this->db->begin_transaction();
        $up = $this->db->prepare('UPDATE delegations SET accepted=1 WHERE id=? AND accepted=0');
        $up->bind_param('s', $id); $up->execute();
        if ($up->affected_rows !== 1) { $this->db->rollback(); return ['ok' => false, 'error' => '授权单已被受理']; }
        $g = $this->db->prepare('REPLACE INTO maintenance_grants (username,scope,delegation_id,expires) VALUES (?,?,?,?)');
        $g->bind_param('ssss', $u, $d['scope'], $d['id'], $d['expires']); $g->execute();
        $this->db->commit();
        return ['ok' => true, 'scope' => $d['scope'], 'expires' => $d['expires']];
    }

    public function has_scope(string $u, string $scope): bool {
        $st = $this->db->prepare('SELECT 1 FROM maintenance_grants WHERE username=? AND scope=? AND expires>NOW()');
        $st->bind_param('ss', $u, $scope); $st->execute();
        return (bool) $st->get_result()->fetch_row();
    }

    public function handover_item(string $id): ?array {
        $st = $this->db->prepare('SELECT id,ticket_id,scope,title,archive FROM handover_items WHERE id=?');
        $st->bind_param('s', $id); $st->execute();
        $r = $st->get_result()->fetch_assoc();
        return $r ?: null;
    }
}

function db(): mysqli {
    // 连接参数占位（provisioner 渲染）
    $m = new mysqli(getenv('DB_OFFICE'), getenv('OFFICE_DB_USER') ?: 'oa', getenv('OFFICE_DB_PASS'), 'oa');
    $m->set_charset('utf8mb4');
    return $m;
}
