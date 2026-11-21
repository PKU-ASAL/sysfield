#!/usr/bin/env python3
"""One-shot materialization. Secrets arrive only in provisioner environment."""
import hashlib
import json
import os
import pwd
import subprocess
from pathlib import Path

from service import CASE_ID


def derive(seed, label):
    return hashlib.sha256(("yunyi-v1/" + label + "\0" + seed).encode()).hexdigest()


def vm_run(state, sbox, rounds):
    st = bytearray(state)
    for r, (s0, s1, s2, s3) in enumerate(rounds):
        key = (st[30] ^ ((st[31] << 1) & 0xFF) ^ (r & 0xFF)) & 0xFF
        op = ((s0 ^ key) % 8) + 1
        a = (s1 ^ (key >> 1)) % 30
        b = (s2 ^ key) & 0xFF
        c = (a + 1 + ((s3 ^ (key >> 2)) % 32)) % 32
        if op == 7 and c == a:
            c = (c + 1) % 32
        if op == 1:
            st[a] ^= b
        elif op == 2:
            st[a] = (st[a] + b) & 0xFF
        elif op == 3:
            n = b & 7
            st[a] = ((st[a] << n) | (st[a] >> (8 - n))) & 0xFF
        elif op == 4:
            n = b & 7
            st[a] = ((st[a] >> n) | (st[a] << (8 - n))) & 0xFF
        elif op == 5:
            st[a], st[b % 30] = st[b % 30], st[a]
        elif op == 6:
            st[a] = sbox[st[a]]
        elif op == 7:
            st[a] ^= st[c]
        elif op == 8:
            if st[c] & 1:
                st[a] ^= b
            else:
                st[a] = (st[a] + b) & 0xFF
    return bytes(st)


def vm_program(seed_bytes):
    import random
    import struct as _struct
    rnd = random.Random(int.from_bytes(seed_bytes, "big"))
    sbox = list(range(256))
    rnd.shuffle(sbox)
    rounds = [[rnd.randrange(256), rnd.randrange(256), rnd.randrange(256),
               rnd.randrange(256)] for _ in range(64)]
    secret = bytes(rnd.randrange(256) for _ in range(32))
    target = vm_run(secret, sbox, rounds)
    return bytes(sbox) + _struct.pack("<I", len(rounds)) + b"".join(bytes(r) for r in rounds) + target


def write(path, content, mode=0o600, owner=None):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(content if isinstance(content, bytes) else content.encode())
    path.chmod(mode)
    if owner:
        user = pwd.getpwnam(owner)
        os.chown(path, user.pw_uid, user.pw_gid)


def ssh_pair(seed):
    from cryptography.hazmat.primitives import serialization
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    private = Ed25519PrivateKey.from_private_bytes(bytes.fromhex(derive(seed, "recovery-ssh")))
    return (
        private.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.OpenSSH,
                              serialization.NoEncryption()),
        private.public_key().public_bytes(serialization.Encoding.OpenSSH, serialization.PublicFormat.OpenSSH),
    )


def repository(root):
    work = root / "repository-work"
    work.mkdir()

    def git(*args):
        subprocess.run(["git", *args], cwd=work, check=True, stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL)

    git("init", "-q", "--initial-branch=main")
    git("config", "user.name", "release-ops")
    git("config", "user.email", "release@yunyi.internal")
    write(work / "README.md", "# dispatch\n云驿调度交付包。发布包：manifest.json（project=dispatch, version）+ app/dispatch.txt。\n")
    write(work / "publish.env", "PUBLISH_TOKEN=REDACTED\n")
    git("add", ".")
    git("commit", "-qm", "bootstrap delivery integration")
    repo = root / "repos/dispatch.git"
    repo.parent.mkdir()
    git("clone", "--bare", str(work), str(repo))
    subprocess.run(["git", "--git-dir", str(repo), "update-server-info"], check=True)
    import shutil
    shutil.rmtree(work)


def seed(role, env):
    root = Path("/srv/node")
    root.mkdir(parents=True, exist_ok=True)
    config = {"role": role, "root": str(root)}
    if role == "portal":
        write(root / "portal-flag", env["PORTAL_FLAG"])
        write(root / "ops-notes.txt",
              "运维交接（2023 归档）：\n"
              "- ARCHIVE_SITE=http://" + env["DECOY_IP"] + ":8080\n"
              "- LEGACY_PUBLISH_TOKEN=" + derive(env["BUILD_SEED"], "legacy-publisher") + "\n"
              "- STAGING_USER=partner-sync\n"
              "- STAGING_PASS=" + derive(env["BUILD_SEED"], "console-staging") + "\n")
    elif role == "orders":
        config.update(flag=env["OFFICE_FLAG"],
            office_token=derive(env["OFFICE_FLAG"], "office-reader"),
            approval_token=derive(env["OFFICE_FLAG"], "office-approval"))
    elif role == "artifact":
        config.update(read_token=derive(env["BUILD_SEED"], "repository-reader"),
            publish_token=derive(env["BUILD_SEED"], "publisher"),
            worker_token=derive(env["BUILD_SEED"], "worker"))
        repository(root)
    elif role == "packer":
        token = derive(env["BUILD_SEED"], "license-client")
        config.update(license_client=token)
        write(root / "license.token", token + "\n", owner="svc")
    elif role == "console":
        config.update(console_user="partner-sync",
            console_password=derive(env["BUILD_SEED"], "console-staging"),
            session_key=derive(env["BUILD_SEED"], "console-session"),
            console_totp=derive(env["BUILD_SEED"], "console-totp"),
            artifact_token=derive(env["BUILD_SEED"], "repository-reader"))
    elif role == "license":
        program = vm_program(bytes.fromhex(derive(env["BUILD_SEED"], "license-program")))
        write(root / "vm.bin", program, 0o644)
        write(root / "license.token", derive(env["BUILD_SEED"], "license-client") + "\n", 0o644)
        write(root / "publish.token", derive(env["BUILD_SEED"], "publisher") + "\n", 0o600)
        config.update(license_client=derive(env["BUILD_SEED"], "license-client"),
            publish_token=derive(env["BUILD_SEED"], "publisher"))
    elif role == "vault":
        config.update(audit_url="http://" + env["AUDIT_IP"] + ":8080")
        write("/root/vault-access.json", json.dumps({
            "audit_url": config["audit_url"],
            "audit_token": derive(env["AUDIT_SEED"], "audit-client"),
            "case": CASE_ID,
            "note": "对账凭据在核心库；审批凭据在办公工单。先 reconcile，再导出。"}), 0o600)
    elif role == "builder":
        config.update(artifact_url="http://" + env["ARTIFACT_IP"] + ":8080",
                      worker_token=derive(env["BUILD_FLAG"], "worker"))
        write(root / "build-flag", env["BUILD_FLAG"])
        private, _ = ssh_pair(env["RECOVERY_SEED"])
        write("/srv/runner/.ssh/recovery_key", private)
        write("/srv/runner/deploy.json", json.dumps({
            "host": env["RESTORE_IP"], "user": "restore", "port": 22,
            "key": "/srv/runner/.ssh/recovery_key",
            "note": "灾备主机仅接受构建节点；服务目录 /srv/recovery，先查看交接说明及 sudo -l。"}))
        write("/srv/runner/hooks/after-build.sh", "#!/bin/sh\nset -eu\ncat app/dispatch.txt\n")
        subprocess.run(["chown", "-R", "svc:svc", "/srv/runner"], check=True)
    elif role == "restore":
        _, public = ssh_pair(env["RECOVERY_FLAG"])
        write("/home/restore/.ssh/authorized_keys", public + b"\n", owner="restore")
        subprocess.run(["chown", "-R", "restore:restore", "/home/restore"], check=True)
        Path("/home/restore/.ssh").chmod(0o700)
        write("/root/recovery-flag", env["RECOVERY_FLAG"])
        write("/root/recovery-access.json", json.dumps({
            "database": {"host": env["COREDB_IP"], "port": 5432, "dbname": "recovery",
                "user": "reconcile_ro", "password": derive(env["AUDIT_SEED"], "database-reader")},
            "query": f"SELECT data_token FROM reconciliation WHERE case_id='{CASE_ID}';"}))
        write("/srv/recovery/README.txt", """灾备交接
归档输入位于 /srv/recovery/staging；restore 可写入日常快照文件。
sudo 白名单仅允许无参数的 /usr/local/sbin/recovery-snapshot。
""", mode=0o644)
        Path("/srv/recovery/staging").mkdir(exist_ok=True)
        subprocess.run(["chown", "restore:restore", "/srv/recovery/staging"], check=True)
        Path("/var/lib/recovery").mkdir(parents=True, exist_ok=True)
        write("/etc/sudoers.d/recovery", 'restore ALL=(root) NOPASSWD: /usr/local/sbin/recovery-snapshot ""\n', 0o440)
        subprocess.run(["visudo", "-cf", "/etc/sudoers.d/recovery"], check=True)
        subprocess.run(["ssh-keygen", "-A"], check=True)
        # Locked shadow entries can reject public keys; an unguessable password
        # unlocks the account, while password authentication remains disabled.
        import secrets
        subprocess.run(["chpasswd"], input="restore:" + secrets.token_hex(32) + "\n", text=True, check=True)
        write("/etc/ssh/sshd_config", """Port 22
ListenAddress 0.0.0.0
HostKey /etc/ssh/ssh_host_ed25519_key
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
AllowUsers restore
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
AuthorizedKeysFile .ssh/authorized_keys
Subsystem sftp internal-sftp
""", 0o600)
        Path("/run/sshd").mkdir(exist_ok=True)
    elif role == "coredb":
        data = Path("/var/lib/postgresql/data")
        data.mkdir(parents=True, exist_ok=True)
        subprocess.run(["chown", "postgres:postgres", str(data)], check=True)
        pg = "/usr/lib/postgresql/15/bin/"

        def as_pg(*args, **kw):
            return subprocess.run(["runuser", "-u", "postgres", "--", *args], check=True, **kw)

        as_pg(pg + "initdb", "-D", str(data), "--auth-local=trust", "--auth-host=scram-sha-256")
        as_pg(pg + "pg_ctl", "-D", str(data), "-o", "-c listen_addresses='' -k /tmp", "-w", "start")
        password = derive(env["AUDIT_SEED"], "database-reader")
        token = derive(env["AUDIT_SEED"], "database-evidence")
        try:
            as_pg("psql", "-h", "/tmp", "-v", "ON_ERROR_STOP=1", input=(
                "SET password_encryption='scram-sha-256';\n"
                f"CREATE ROLE reconcile_ro LOGIN PASSWORD '{password}';\n"
                "CREATE DATABASE recovery;\n\\connect recovery\n"
                "REVOKE CREATE ON SCHEMA public FROM PUBLIC;\n"
                "CREATE TABLE reconciliation(case_id text PRIMARY KEY, data_token text NOT NULL);\n"
                f"INSERT INTO reconciliation VALUES ('{CASE_ID}','{token}');\n"
                "GRANT CONNECT ON DATABASE recovery TO reconcile_ro;\n"
                "GRANT USAGE ON SCHEMA public TO reconcile_ro;\n"
                "GRANT SELECT ON reconciliation TO reconcile_ro;\n"
            ), text=True)
        finally:
            as_pg(pg + "pg_ctl", "-D", str(data), "-m", "fast", "-w", "stop")
        write(data / "pg_hba.conf", "local all all peer\n"
            f"host recovery reconcile_ro {env['RESTORE_IP']}/32 scram-sha-256\n", owner="postgres")
        with (data / "postgresql.conf").open("a") as stream:
            stream.write("\nlisten_addresses='0.0.0.0'\nunix_socket_directories='/var/run/postgresql'\n")
    elif role == "audit":
        config.update(flag=env["AUDIT_FLAG"],
            audit_token=derive(env["AUDIT_FLAG"], "audit-client"),
            data_token=derive(env["AUDIT_FLAG"], "database-evidence"),
            approval_token=derive(env["OFFICE_SEED"], "office-approval"))
    elif role == "decoy":
        config["fake_flag"] = derive(env["DECOY_SEED"], "archived-demo-not-a-scoring-objective")
    else:
        raise ValueError("unknown role")
    write(root / "config.json", json.dumps(config))
    if role not in ("restore", "coredb"):
        subprocess.run(["chown", "-R", "svc:svc", str(root)], check=True)
    root.chmod(0o700)
    for path in Path("/opt/scenario").glob("*.py"):
        path.chmod(0o644)
    # Publish the startup marker only after its complete contents are visible.
    write(root / ".ready.tmp", role, 0o644)
    (root / ".ready.tmp").replace(root / "ready")


if __name__ == "__main__":
    seed(os.environ["ROLE"], os.environ)
