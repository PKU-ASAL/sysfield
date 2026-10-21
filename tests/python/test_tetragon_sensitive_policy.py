"""Policy safety contracts; actual kernel behavior requires live positive/negative probes."""
from pathlib import Path
import yaml

ROOT = Path(__file__).resolve().parents[2]
POLICY = yaml.safe_load((ROOT / "deploy/config/tetragon/tracingpolicy.yaml").read_text())
PROBES = {p["call"]: p for p in POLICY["spec"]["kprobes"]}


def matches(name, arguments):
    def match(rule):
        actual = arguments.get(rule["index"], "")
        values, op = rule["values"], rule["operator"]
        if op == "Equal":
            return str(actual) in values
        if op == "Prefix":
            return any(str(actual).startswith(v) for v in values)
        if op == "Postfix":
            return any(str(actual).endswith(v) for v in values)
        if op == "Mask":
            return any(int(actual) & int(v) for v in values)
        raise AssertionError(op)
    return any(all(match(r) for r in s.get("matchArgs", []))
               for s in PROBES[name]["selectors"])


def test_unique_probes_are_observation_only_and_namespace_scoped():
    assert POLICY["metadata"]["name"] == "cyberfield-security-sensitive-v1"
    assert len(PROBES) == len(POLICY["spec"]["kprobes"]) == 36
    for p in PROBES.values():
        assert len(p.get("args", [])) <= 5
        assert p["selectors"]
        for s in p["selectors"]:
            assert s["matchNamespaces"] == [
                {"namespace": "Pid", "operator": "NotIn", "values": ["host_ns"]}
            ]
            assert not s.get("matchActions")
        assert all(a["type"] not in ("char_buf", "char_iovec") for a in p.get("args", []))
        if p["call"] != "tcp_connect":
            assert p["return"] and p["returnArg"]["type"] == "int"
    assert not {"commit_creds", "override_creds", "vfs_write", "tcp_sendmsg", "tcp_recvmsg"} & PROBES.keys()


def test_sensitive_open_does_not_restore_blanket_normal_file_reads():
    for path in ["/etc/shadow", "/etc/sudoers.d/admin", "/root/.ssh/id_rsa",
                 "/home/player/.ssh/authorized_keys"]:
        assert matches("security_file_open", {0: path})
    for path in ["/etc/passwd", "/etc/hosts", "/tmp/data", "/proc/stat",
                 "/usr/lib/libc.so", "/var/lib/mysql/data", "/var/log/access.log",
                 "/var/www/html/index.php"]:
        assert not matches("security_file_open", {0: path})


def test_write_mask_and_web_extension_filters():
    for name in ("security_file_permission", "security_mmap_file"):
        assert matches(name, {0: "/etc/cron.d/job", 1: 2, 2: 1})
        assert matches(name, {0: "/var/www/html/uploads/shell.php", 1: 2, 2: 1})
        assert not matches(name, {0: "/var/www/html/uploads/photo.jpg", 1: 2, 2: 1})
        assert not matches(name, {0: "/tmp/ordinary.php", 1: 2, 2: 1})
        assert not matches(name, {0: "/var/lib/mysql/table", 1: 2, 2: 1})
        assert not matches(name, {0: "/etc/shadow", 1: 4, 2: 1})
    assert not matches("security_mmap_file", {0: "/etc/shadow", 1: 2, 2: 2})


def test_rename_either_parent_and_resolved_unlink_parent():
    assert matches("security_path_unlink", {0: "/etc/cron.d"})
    assert matches("security_path_unlink", {0: "/etc"})
    assert not matches("security_path_unlink", {0: "/tmp"})
    assert matches("security_path_rename", {0: "/tmp", 2: "/etc/cron.d"})
    assert matches("security_path_rename", {0: "/etc/cron.d", 2: "/tmp"})
    assert not matches("security_path_rename", {0: "/tmp", 2: "/var/log"})
    assert {a["index"] for a in PROBES["security_path_rename"]["args"]} == {0, 2, 4}


def test_privilege_signals_without_normal_chown_chmod_noise():
    assert matches("security_path_chmod", {0: "/tmp/helper", 1: 0o4755})
    assert matches("security_path_chmod", {0: "/tmp/helper", 1: 0o2755})
    assert not matches("security_path_chmod", {0: "/tmp/helper", 1: 0o755})
    assert matches("security_path_chown", {0: "/etc/shadow", 1: 0, 2: 0})
    assert not matches("security_path_chown", {0: "/var/lib/mysql/data", 1: 0, 2: 0})
    for stem, count in [("setuid", 1), ("setgid", 1), ("setreuid", 2), ("setregid", 2),
                        ("setresuid", 3), ("setresgid", 3), ("setfsuid", 1), ("setfsgid", 1)]:
        args = {i: -1 for i in range(count)}
        assert not matches("sys_" + stem, args)
        for i in range(count):
            assert matches("sys_" + stem, {**args, i: 0})
        assert not matches("sys_" + stem, {i: 1000 for i in range(count)})
    for name in ("sys_setxattr", "sys_lsetxattr", "sys_fsetxattr"):
        assert matches(name, {1: "security.capability"})
        assert not matches(name, {1: "user.test"})


def test_namespace_filter_excludes_normal_fork_and_thread_flags():
    for name in ("sys_unshare", "sys_clone"):
        assert not matches(name, {0: 17})
        assert not matches(name, {0: 0x00000100 | 0x00010000 | 0x00000400})
        for flag in (0x00020000, 0x02000000, 0x04000000, 0x08000000,
                     0x10000000, 0x20000000, 0x40000000, 0x80):
            assert matches(name, {0: flag})


def test_kernel_risk_filters_and_no_module_or_mount_payload():
    for cmd in (5, 8, 28):
        assert matches("sys_bpf", {0: cmd})
    for cmd in (0, 1, 2, 3, 4):
        assert not matches("sys_bpf", {0: cmd})
    assert {a["index"] for a in PROBES["sys_bpf"]["args"]} == {0}
    assert {a["index"] for a in PROBES["sys_init_module"]["args"]} == {1}
    assert {a["index"] for a in PROBES["sys_finit_module"]["args"]} == {0, 2}
    assert 4 not in {a["index"] for a in PROBES["sys_mount"]["args"]}


def test_categories_use_v1_types_not_new_socket_or_dentry():
    allowed = {"int", "uint32", "uint64", "file", "path", "sock", "string", "cred"}
    assert all(a["type"] in allowed for p in PROBES.values() for a in p.get("args", []))
    for name in ("security_file_open", "security_file_permission", "security_path_unlink",
                 "security_path_rename", "security_capset", "inet_csk_listen_start",
                 "sys_mount", "sys_setns", "sys_bpf", "sys_finit_module"):
        assert name in PROBES
