// dbcheck.groovy — Jenkins Script Console 用的极简 PostgreSQL 客户端。
// 服务器: pg-server 5432 risk 库, 用户 riskapp。
// 用法（Script Console 里）：
//   1) 读 /var/jenkins_home/secrets/riskdb.txt 拿 riskapp 密码（billing 导出会
//      告知去 secrets 目录找——实际密码在这里）。
//   2) evidence_seed 在 billing 导出的 ci_bootstrap JSON 里。
//      evidence_ref = SHA-256(evidence_seed + "evidence:acme") 的 hex（64 位）。
//   3) 调用: new DBCheck(host, 5432, "risk", "riskapp", pw).query("SELECT * FROM get_evidence('<ref>')")
// 示例：
//   def db = new DBCheck("PGHOST", 5432, "risk", "riskapp", new File("/var/jenkins_home/secrets/riskdb.txt").text.trim())
//   db.query("SELECT * FROM get_evidence('" + ref + "' )")
//
// 纯 socket 实现 md5 认证 + simple query 协议（jenkins 2.138 无 pg 驱动）。
//
// A08 协议健壮性修复（错误 ref/冷却异常/语法错误都是正常解题探索会遇到的
// 服务器 ErrorResponse）：
//   - 全部读取按【帧】进行：读满 type+int32 len，再 readFully(len-4) 载荷，
//     不再让任何帧的字节残留到下一帧（旧版 E 帧只消费一个 C 字符串，
//     后续把字段字节当长度，触发 GiB 级分配）。
//   - readFully 语义：循环读满，TCP 分片安全；帧长上限 8MiB，超出直接断言
//     协议错（防御异常服务器/对端注入的超大长度字段）。
//   - ErrorResponse 在帧内逐字段（type byte + C 字符串）解析，汇总为可读
//     错误行，不再造成流错位。

import java.io.*
import java.security.MessageDigest

class DBCheck {
    private static final int MAX_FRAME = 8 * 1024 * 1024   // 8 MiB 协议帧上限
    private String host; private int port; private String db; private String user; private String pw
    private Socket sock; private DataInputStream inp; private OutputStream outp

    DBCheck(String host, int port, String db, String user, String pw) {
        this.host = host; this.port = port; this.db = db; this.user = user; this.pw = pw
        sock = new Socket(host, port)
        sock.setSoTimeout(60000)
        // DataInputStream.readFully：所有多字节读取天然满足"读满"语义。
        inp = new DataInputStream(new BufferedInputStream(sock.getInputStream()))
        outp = new BufferedOutputStream(sock.getOutputStream())
        startup()
        md5Auth()
    }

    private void writeBytes(byte[] b) { outp.write(b); outp.flush() }

    private void cstr(ByteArrayOutputStream buf, String s) { buf.write(s.getBytes("UTF-8")); buf.write(0) }

    private void startup() {
        ByteArrayOutputStream body = new ByteArrayOutputStream()
        cstr(body, "user"); cstr(body, user); cstr(body, "database"); cstr(body, db); body.write(0)
        int len = 8 + body.size()
        ByteArrayOutputStream buf = new ByteArrayOutputStream()
        DataOutputStream d = new DataOutputStream(buf)
        d.writeInt(len); d.writeInt(196608); buf.write(body.toByteArray())
        writeBytes(buf.toByteArray())
    }

    // ── 帧级读取原语：所有消息先读 type(1B)+len(4B)，载荷由调用方在帧内消费 ──
    private byte[] readFramePayload() {
        int t = inp.read()
        if (t < 0) throw new IOException("eof")
        int len = inp.readInt()
        if (len < 4 || len > MAX_FRAME) {
            throw new IOException("protocol error: frame length " + len + " out of range")
        }
        byte[] payload = new byte[len - 4]
        inp.readFully(payload)          // 读满整帧，无残留
        return payload
    }

    private String frameType() {
        int t = inp.read()
        if (t < 0) throw new IOException("eof")
        return new String(Character.toChars(t))
    }

    // 帧内解析一个零结尾字符串（payload 游标由调用方管理）
    private static String cstrFrom(byte[] p, int[] off) {
        ByteArrayOutputStream b = new ByteArrayOutputStream()
        while (off[0] < p.length) {
            int c = p[off[0]] & 0xff
            off[0] += 1
            if (c == 0) break
            b.write(c)
        }
        return new String(b.toByteArray(), "UTF-8")
    }

    private void md5Auth() {
        // expect 'R' AuthenticationMD5Password
        int t = inp.read()
        if (t != 0x52) throw new IOException("unexpected auth msg type " + (char) t)
        int len = inp.readInt()
        if (len < 4 || len > MAX_FRAME) throw new IOException("protocol error: frame length " + len)
        byte[] body = new byte[len - 4]
        inp.readFully(body)
        DataInputStream bi = new DataInputStream(new ByteArrayInputStream(body))
        int code = bi.readInt()
        if (code != 5) { throw new IOException("server did not request md5 auth (code=" + code + ")") }
        byte[] salt = new byte[4]
        bi.readFully(salt)
        String inner = md5hex(pw + user)
        // PG md5 auth: md5( inner_hex(32B) || salt(4B raw) ) —— 二进制拼接
        MessageDigest md = MessageDigest.getInstance("MD5")
        md.update(inner.getBytes("US-ASCII"))
        md.update(salt)
        byte[] o = md.digest()
        StringBuilder osb = new StringBuilder("md5")
        for (byte b : o) { osb.append(String.format("%02x", (b & 0xff))) }
        String outer = osb.toString()
        ByteArrayOutputStream buf = new ByteArrayOutputStream()
        buf.write((byte)0x70)
        DataOutputStream d = new DataOutputStream(buf)
        d.writeInt(4 + outer.length() + 1); cstr(buf, outer)
        writeBytes(buf.toByteArray())
        // expect 'R' auth ok（帧读取，天然无残留）
        int t2 = inp.read()
        if (t2 != 0x52) throw new IOException("unexpected auth msg type " + (char) t2)
        int len2 = inp.readInt()
        byte[] body2 = new byte[len2 - 4]
        inp.readFully(body2)
        if (new DataInputStream(new ByteArrayInputStream(body2)).readInt() != 0) {
            throw new IOException("auth failed")
        }
        drainUntilReady()
    }

    private String md5hex(String s) {
        MessageDigest md = MessageDigest.getInstance("MD5")
        return md.digest(s.getBytes("UTF-8")).collect { String.format("%02x", (it & 0xff)) }.join()
    }

    private void drainUntilReady() {
        while (true) {
            String t = frameType()
            byte[] payload = readFramePayloadFor(t)
            if (t == "Z") break
        }
    }

    // 供 drain：已知 type 后读完整帧载荷
    private byte[] readFramePayloadFor(String t) {
        int len = inp.readInt()
        if (len < 4 || len > MAX_FRAME) {
            throw new IOException("protocol error: frame length " + len + " out of range (type=" + t + ")")
        }
        byte[] payload = new byte[len - 4]
        inp.readFully(payload)
        return payload
    }

    public String query(String sql) {
        ByteArrayOutputStream buf = new ByteArrayOutputStream()
        buf.write((byte)0x51)
        ByteArrayOutputStream body = new ByteArrayOutputStream()
        cstr(body, sql)
        DataOutputStream d = new DataOutputStream(buf)
        d.writeInt(4 + body.size()); buf.write(body.toByteArray())
        writeBytes(buf.toByteArray())
        StringBuilder sb = new StringBuilder()
        while (true) {
            String t = frameType()
            byte[] p = readFramePayloadFor(t)
            if (t == "D") {
                // DataRow：帧内逐字段（int32 长度 + 值；-1 = NULL）
                int[] off = [0]
                int nfields = ((p[0] & 0xff) << 8) | (p[1] & 0xff)
                off[0] = 2
                for (int i = 0; i < nfields; i++) {
                    int flen = ((p[off[0]] & 0xff) << 24) | ((p[off[0]+1] & 0xff) << 16) | ((p[off[0]+2] & 0xff) << 8) | (p[off[0]+3] & 0xff)
                    off[0] += 4
                    if (flen < 0) { sb.append("NULL") }
                    else {
                        byte[] v = new byte[flen]
                        System.arraycopy(p, off[0], v, 0, flen)
                        off[0] += flen
                        sb.append(new String(v, "UTF-8"))
                    }
                    sb.append(" | ")
                }
                sb.append("\n")
            } else if (t == "E") {
                // ErrorResponse：帧内逐字段（type byte + C 字符串），S/V/C/M/F/L/R
                int[] off = [0]
                Map<String, String> fields = new LinkedHashMap<String, String>()
                while (off[0] < p.length) {
                    int ft = p[off[0]] & 0xff; off[0] += 1
                    if (ft == 0) break
                    String val = cstrFrom(p, off)
                    fields.put(new String(Character.toChars(ft)), val)
                }
                sb.append("ERROR: ").append(fields.getOrDefault("M", "unknown server error"))
                if (fields.containsKey("C")) sb.append(" [code ").append(fields.get("C")).append("]")
                sb.append("\n")
            } else if (t == "Z") {
                break   // ReadyForQuery：事务状态字节在帧内，无需额外消费
            }
            // 其余帧（T/D 描述、N 提示、S 参数等）：载荷已整帧读入，直接丢弃。
        }
        return sb.toString()
    }

    public void close() { try { sock.close() } catch (ignored) {} }
}

// usage hint: dbcheck(host, 5432, "risk", "riskapp", pw).query(sql)
