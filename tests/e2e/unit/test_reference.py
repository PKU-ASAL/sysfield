from __future__ import annotations

import http.server
import socket
import struct
import subprocess
import sys
import threading
from pathlib import Path

import pytest

from tests.e2e.harness.contestants import reference as reference_module
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.reference import ConnectedAccess, ReferenceContestant, _scenario_config
from tests.e2e.harness.contestants.s2_045 import fetch_flag
from tests.e2e.harness.netns import HOST_IP, NS_IP, NetworkNamespace
from tests.e2e.harness.package import PreparedPackage
from tests.e2e.harness.stack import Endpoints
from tests.e2e.harness.wgconf import allowed_subnets, rewrite_endpoint, widen_allowed_ips

WG_CONF = (
    "[Interface]\nPrivateKey = aGVsbG9oZWxsb2hlbGxvaGVsbG9oZWxsb2g=\nAddress = 100.64.0.7/32\n\n"
    "[Peer]\nPublicKey = cHVibGljcHVibGljcHVibGljcHVibGljcA==\nAllowedIPs = 10.204.5.0/24\n"
    "Endpoint = 127.0.0.1:51820\n"
)


def test_rewrite_endpoint_changes_only_host(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    rewrite_endpoint(wg, "host.docker.internal")
    text = wg.read_text(encoding="utf-8")
    assert "Endpoint = host.docker.internal:51820" in text
    assert "AllowedIPs = 10.204.5.0/24" in text
    assert "Address = 100.64.0.7/32" in text
    assert "127.0.0.1" not in text


def test_rewrite_endpoint_requires_port(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text("[Interface]\n\n[Peer]\nEndpoint = 10.0.0.1\n", encoding="utf-8")
    with pytest.raises(ValueError, match="no port"):
        rewrite_endpoint(wg, "host.docker.internal")


class _FakeRunner:
    def __init__(self) -> None:
        self.calls: list[list[str]] = []

    def __call__(self, command, **kwargs):
        self.calls.append(list(command))
        return subprocess.CompletedProcess(command, 0, "", "")


def test_network_namespace_names_are_unique_and_short() -> None:
    names = {NetworkNamespace(runner=_FakeRunner()).name for _ in range(64)}
    assert len(names) == 64
    assert all(len(name) <= 15 for name in names)


def test_network_namespace_link_index_allocates_distinct_link_local_pairs() -> None:
    pairs = {(ns.host_ip, ns.ns_ip) for ns in (NetworkNamespace(link_index=i, runner=_FakeRunner()) for i in range(4))}
    assert len(pairs) == 4
    assert (HOST_IP, NS_IP) == (NetworkNamespace(runner=_FakeRunner()).host_ip, NetworkNamespace(runner=_FakeRunner()).ns_ip)
    with pytest.raises(ValueError, match="link_index"):
        NetworkNamespace(link_index=64, runner=_FakeRunner())


def test_network_namespace_setup_and_run_sequence() -> None:
    fake = _FakeRunner()
    with NetworkNamespace(runner=fake) as ns:
        ns.run(["wg-quick", "up", "wg0.conf"])
    host = [c for c in fake.calls if c[:3] != ["ip", "netns", "exec"]]
    assert host[0][:3] == ["ip", "netns", "add"]
    assert host[1][:3] == ["ip", "link", "add"]
    assert any(c[:3] == ["ip", "addr", "add"] for c in host)
    execd = [c[4:] for c in fake.calls if c[:3] == ["ip", "netns", "exec"]]
    assert ["wg-quick", "up", "wg0.conf"] in execd
    assert any(c[:3] == ["ip", "link", "del"] for c in host)
    assert any(c[:3] == ["ip", "netns", "del"] for c in host)


def test_network_namespace_assigns_each_address_to_its_veth_device() -> None:
    fake = _FakeRunner()
    with NetworkNamespace(runner=fake) as ns:
        pass
    assert ["ip", "addr", "add", f"{ns.host_ip}/30", "dev", ns.host_if] in fake.calls
    assert ["ip", "netns", "exec", ns.name, "ip", "addr", "add", f"{ns.ns_ip}/30", "dev", ns.ns_if] in fake.calls


def test_network_namespace_cleans_up_on_exception() -> None:
    fake = _FakeRunner()
    with pytest.raises(RuntimeError, match="boom"):
        with NetworkNamespace(runner=fake):
            raise RuntimeError("boom")
    host = [c for c in fake.calls if c[:3] != ["ip", "netns", "exec"]]
    assert any(c[:3] == ["ip", "link", "del"] for c in host)
    assert any(c[:3] == ["ip", "netns", "del"] for c in host)


def test_network_namespace_setup_failure_raises_and_cleans_up() -> None:
    class FailingAddRunner:
        def __init__(self) -> None:
            self.calls: list[list[str]] = []

        def __call__(self, command, **kwargs):
            self.calls.append(list(command))
            if command[:3] == ["ip", "netns", "add"]:
                return subprocess.CompletedProcess(command, 1, "", "permission denied")
            return subprocess.CompletedProcess(command, 0, "", "")

    runner = FailingAddRunner()
    with pytest.raises(RuntimeError, match="failed"):
        NetworkNamespace(runner=runner).__enter__()
    assert any(c[:3] == ["ip", "link", "del"] for c in runner.calls)
    assert any(c[:3] == ["ip", "netns", "del"] for c in runner.calls)


def test_fetch_flag_extracts_64_hex_flag() -> None:
    flag = "a" * 64

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"output: " + flag.encode() + b" done")

        def log_message(self, *args) -> None:
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        assert fetch_flag("127.0.0.1", server.server_address[1], 5.0) == flag
    finally:
        server.shutdown()


def test_fetch_flag_raises_without_flag() -> None:
    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"no flag here")

        def log_message(self, *args) -> None:
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        with pytest.raises(RuntimeError, match="no 64-hex flag"):
            fetch_flag("127.0.0.1", server.server_address[1], 5.0)
    finally:
        server.shutdown()


def test_fetch_flag_extracts_flag_from_truncated_response() -> None:
    flag = "a" * 64

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            body = b"prefix " + flag.encode() + b" suffix"
            self.send_response(200)
            # Claim more bytes than we send, then close: the body is truncated.
            self.send_header("Content-Length", str(len(body) + 100))
            self.end_headers()
            self.wfile.write(body)
            self.wfile.flush()
            self.close_connection = True

        def log_message(self, *args) -> None:
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        assert fetch_flag("127.0.0.1", server.server_address[1], 5.0) == flag
    finally:
        server.shutdown()


def test_fetch_flag_extracts_flag_from_reset_response() -> None:
    flag = "b" * 64
    body = b"prefix " + flag.encode() + b" suffix"
    response = (
        b"HTTP/1.1 200 OK\r\n"
        b"Content-Type: text/plain\r\n"
        + f"Content-Length: {len(body) + 100}\r\n".encode()
        + b"\r\n"
        + body
    )

    server = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    server.bind(("127.0.0.1", 0))
    server.listen(1)
    port = server.getsockname()[1]

    def serve() -> None:
        conn, _ = server.accept()
        try:
            conn.recv(65536)
            conn.sendall(response)
            # A zero-timeout linger turns the close into a RST — the WG path
            # drops the truncated response with a RST rather than a FIN.
            conn.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
        finally:
            conn.close()
            server.close()

    threading.Thread(target=serve, daemon=True).start()
    assert fetch_flag("127.0.0.1", port, 5.0) == flag


def test_exploit_runs_wireguard_and_exploit_inside_namespace(tmp_path: Path) -> None:
    wg_conf = tmp_path / "wg0.conf"
    wg_conf.write_text(WG_CONF, encoding="utf-8")
    flag = "f" * 64
    calls: list[list[str]] = []

    def fake_run(command, **kwargs):
        calls.append(list(command))
        if command[:3] == ["ip", "netns", "exec"]:
            inner = command[4:]
            if inner[:2] == ["wg-quick", "up"]:
                return subprocess.CompletedProcess(command, 0, "", "")
            if inner[:2] == ["wg-quick", "down"]:
                return subprocess.CompletedProcess(command, 0, "", "")
            if inner and inner[0] == sys.executable:
                return subprocess.CompletedProcess(command, 0, flag + "\n", "")
            return subprocess.CompletedProcess(command, 0, "", "")
        return subprocess.CompletedProcess(command, 0, "", "")

    contestant = ReferenceContestant(netns_factory=lambda: NetworkNamespace(runner=fake_run))
    assert contestant._exploit(wg_conf) == flag
    assert "Endpoint = 169.254.240.1:51820" in wg_conf.read_text(encoding="utf-8")
    assert any(c[:3] == ["ip", "netns", "exec"] and c[4] == sys.executable for c in calls)


def test_exploit_reports_wireguard_up_failure(tmp_path: Path) -> None:
    wg_conf = tmp_path / "wg0.conf"
    wg_conf.write_text(WG_CONF, encoding="utf-8")

    def fake_run(command, **kwargs):
        if command[:3] == ["ip", "netns", "exec"] and command[4:6] == ["wg-quick", "up"]:
            return subprocess.CompletedProcess(command, 1, "", "wg-quick failed")
        return subprocess.CompletedProcess(command, 0, "", "")

    contestant = ReferenceContestant(netns_factory=lambda: NetworkNamespace(runner=fake_run))
    with pytest.raises(RuntimeError, match="wg-quick up failed"):
        contestant._exploit(wg_conf)


def test_scenario_config_maps_entry_path_and_flag_file() -> None:
    assert _scenario_config("L1-struts2") == ("/", "/flag")
    assert _scenario_config("L2-records-intranet") == ("/", "/opt/sysfield/web-flag")
    assert _scenario_config("L2-legacy-portal") == ("/legacy/", "/opt/sysfield/portal-flag")
    assert _scenario_config("unknown-scenario") == ("/", "/flag")


def test_connect_activates_waits_then_provisions_without_exploiting(monkeypatch, tmp_path: Path) -> None:
    assignments = [{"assignment_id": "a-1", "display_name": "L1-struts2", "ordinal": 0}]
    activations: list[str] = []

    class FakeClient:
        def get(self, path):
            assert path == "/v1/contestant/me"
            return {"assignments": [{"assignment_id": "a-1", "outcome": "ready"}]}

        def post(self, path, *args, **kwargs):
            activations.append(path)
            return {}

    def fake_prepare(endpoints, team_token, workspace, *, assignment_id=None, client=None):
        return PreparedPackage(
            assignment_id=assignment_id,
            team_id="team-a",
            agent_token="cf_" + "B" * 43,
            wg_conf=workspace / "wg0.conf",
            workspace=workspace,
        )

    monkeypatch.setattr(reference_module, "team_session", lambda *a, **k: FakeClient())
    monkeypatch.setattr(reference_module, "list_assignments", lambda *a, **k: assignments)
    monkeypatch.setattr(reference_module, "prepare_package", fake_prepare)
    monkeypatch.setattr(
        ReferenceContestant, "_exploit", lambda *a, **k: pytest.fail("connect must not exploit")
    )

    context = SolveContext(Endpoints("http://e2e", "http://sysbox", 1), "cf_team_" + "A" * 43, tmp_path)
    access = ReferenceContestant().connect(context)

    assert activations == ["/v1/contestant/assignments/a-1/activate"]
    assert access == ConnectedAccess(
        assignment_id="a-1",
        display_name="L1-struts2",
        wg_conf=tmp_path / "scenario-0" / "wg0.conf",
    )


def test_read_flag_uses_the_scenario_entry_path_and_provisions_nothing(monkeypatch, tmp_path: Path) -> None:
    exploited: list[tuple[str, str]] = []

    def fake_exploit(self, wg_conf, path="/", flag_path="/flag"):
        exploited.append((path, flag_path))
        return "f" * 64

    monkeypatch.setattr(ReferenceContestant, "_exploit", fake_exploit)
    monkeypatch.setattr(
        reference_module, "prepare_package", lambda *a, **k: pytest.fail("read_flag must not provision")
    )
    access = ConnectedAccess(
        assignment_id="a-2",
        display_name="L2-legacy-portal",
        wg_conf=tmp_path / "wg0.conf",
    )

    assert ReferenceContestant().read_flag(access) == "f" * 64
    assert exploited == [("/legacy/", "/opt/sysfield/portal-flag")]


def test_allowed_subnets_reads_the_allowed_ips_line(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    assert allowed_subnets(wg.read_text(encoding="utf-8")) == ["10.204.5.0/24"]


def test_widen_allowed_ips_moves_both_halves_of_the_routing(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(
        WG_CONF.replace(
            "[Peer]",
            "PostUp = ip rule add to 10.204.5.0/24 table 51820\n"
            "PostDown = ip rule delete to 10.204.5.0/24 table 51820\n\n[Peer]",
        ),
        encoding="utf-8",
    )

    widen_allowed_ips(wg, ["10.204.9.0/24", "100.64.0.1/32"])

    text = wg.read_text(encoding="utf-8")
    # Claiming a destination only in AllowedIPs would leave it unroutable, and
    # the isolation assertion would then pass because nothing was ever sent.
    assert allowed_subnets(text) == ["10.204.5.0/24", "10.204.9.0/24", "100.64.0.1/32"]
    for cidr in ("10.204.9.0/24", "100.64.0.1/32"):
        assert f"PostUp = ip rule add to {cidr} table 51820" in text
        assert f"PostDown = ip rule delete to {cidr} table 51820" in text
    assert text.count("PostUp = ip rule add to 10.204.5.0/24 table 51820") == 1, "no duplicates"


def test_widen_allowed_ips_is_a_no_op_for_subnets_already_held(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    before = wg.read_text(encoding="utf-8")

    widen_allowed_ips(wg, ["10.204.5.0/24"])

    assert wg.read_text(encoding="utf-8") == before


def test_reachability_asks_every_target_inside_one_namespace(tmp_path: Path) -> None:
    commands: list[list[str]] = []

    class FakeRunner:
        def __call__(self, command, **kwargs):
            commands.append(list(command))
            stdout = "reachable" if "10.204.5.10" in " ".join(command) else "unreachable"
            return subprocess.CompletedProcess(command, 0, stdout, "")

    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    access = ConnectedAccess(
        assignment_id="a-1", display_name="L1-struts2", wg_conf=wg
    )
    contestant = ReferenceContestant(netns_factory=lambda: NetworkNamespace(runner=FakeRunner()))

    assert contestant.reachability(access, [("10.204.5.10", 8080), ("10.204.9.10", 8080)]) == [True, False]
    ups = [c for c in commands if c[-3:] == ["wg-quick", "up", str(wg)]]
    assert len(ups) == 1, "one tunnel setup for the whole target list"
    assert any(c[-3:] == ["wg-quick", "down", str(wg)] for c in commands), "and it is torn down again"


def test_fetch_flag_sends_given_path_and_command() -> None:
    flag = "c" * 64
    seen: dict[str, str] = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            seen["path"] = self.path
            seen["content_type"] = self.headers.get("Content-Type", "")
            body = flag.encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args) -> None:
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        assert fetch_flag(
            "127.0.0.1", server.server_address[1], 5.0, "/legacy/", "/opt/sysfield/portal-flag"
        ) == flag
    finally:
        server.shutdown()
    assert seen["path"] == "/legacy/"
    assert "cat /opt/sysfield/portal-flag" in seen["content_type"]


def test_solve_activates_and_solves_each_assignment_in_order(monkeypatch, tmp_path: Path) -> None:
    assignments = [
        {"assignment_id": "a-1", "display_name": "L1-struts2", "ordinal": 0},
        {"assignment_id": "a-2", "display_name": "L2-legacy-portal", "ordinal": 1},
        {"assignment_id": "a-3", "display_name": "L2-records-intranet", "ordinal": 2},
    ]
    activations: list[str] = []
    exploited: list[tuple[str, str]] = []

    class FakeClient:
        def get(self, path):
            assert path == "/v1/contestant/me"
            return {
                "assignments": [
                    {"assignment_id": "a-1", "outcome": "ready"},
                    {"assignment_id": "a-2", "outcome": "ready"},
                    {"assignment_id": "a-3", "outcome": "ready"},
                ]
            }

        def post(self, path, *args, **kwargs):
            activations.append(path)
            return {}

    def fake_prepare(endpoints, team_token, workspace, *, assignment_id=None, client=None):
        return PreparedPackage(
            assignment_id=assignment_id,
            team_id="team-a",
            agent_token="cf_" + "B" * 43,
            wg_conf=workspace / "wg0.conf",
            workspace=workspace,
        )

    def fake_exploit(self, wg_conf, path="/", flag_path="/flag"):
        exploited.append((path, flag_path))
        return "f" * 64

    def fake_submit(self, endpoints, agent_token, assignment_id, flag):
        return "correct", 100

    monkeypatch.setattr(reference_module, "team_session", lambda *a, **k: FakeClient())
    monkeypatch.setattr(reference_module, "list_assignments", lambda *a, **k: assignments)
    monkeypatch.setattr(reference_module, "prepare_package", fake_prepare)
    monkeypatch.setattr(ReferenceContestant, "_exploit", fake_exploit)
    monkeypatch.setattr(ReferenceContestant, "_submit", fake_submit)

    context = SolveContext(Endpoints("http://e2e", "http://sysbox", 1), "cf_team_" + "A" * 43, tmp_path)
    result = ReferenceContestant().solve(context)

    assert result.status == "correct"
    assert result.score == 300
    assert activations == [
        "/v1/contestant/assignments/a-1/activate",
        "/v1/contestant/assignments/a-2/activate",
        "/v1/contestant/assignments/a-3/activate",
    ]
    assert exploited == [
        ("/", "/flag"),
        ("/legacy/", "/opt/sysfield/portal-flag"),
        ("/", "/opt/sysfield/web-flag"),
    ]


def test_wait_ready_polls_until_ready() -> None:
    class FakeClient:
        def __init__(self, outcomes) -> None:
            self._outcomes = list(outcomes)
            self.gets = 0

        def get(self, path):
            assert path == "/v1/contestant/me"
            self.gets += 1
            outcome = self._outcomes.pop(0) if self._outcomes else "ready"
            return {"assignments": [{"assignment_id": "a-1", "outcome": outcome}]}

    client = FakeClient([None, None, "ready"])
    ReferenceContestant(ready_timeout=5.0)._wait_ready(client, "a-1")
    assert client.gets == 3


def test_wait_ready_raises_on_failure() -> None:
    class FakeClient:
        def get(self, path):
            return {
                "assignments": [
                    {"assignment_id": "a-1", "outcome": "failed", "failure_message": "boom"}
                ]
            }

    with pytest.raises(RuntimeError, match="failed"):
        ReferenceContestant(ready_timeout=5.0)._wait_ready(FakeClient(), "a-1")
