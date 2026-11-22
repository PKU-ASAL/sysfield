"""The mergeable per-window state must equal the one-shot analysis, however events are batched."""
import json
import random

import pytest

from detection.core.rules.telemetry_rules import analyze_records, load_policy
from detection.core.rules.telemetry_window import WindowState

WINDOW_START = 1_794_009_600  # a multiple of 30 (and of 60)
COMMANDS = [
    ("/bin/sh", "-c nmap 10.0.0.1"), ("/usr/bin/base64", "-d /tmp/x"), ("/bin/cat", "/etc/passwd"),
    ("/bin/sh", "-c crontab -l"), ("/bin/bash", "-c 'cat /flag && echo done'"),
    ("/bin/ls", "-la"), ("/usr/bin/curl", "-fsS http://127.0.0.1:8080/"), ("/bin/cat", "/flag"),
]


def stamp(offset):
    from datetime import datetime, timezone
    return datetime.fromtimestamp(WINDOW_START + offset, timezone.utc).isoformat().replace("+00:00", "Z")


def command_event(rng, number, containers):
    binary, arguments = rng.choice(COMMANDS)
    exec_id = f"exec-{rng.randrange(8)}" if rng.random() < 0.5 else f"exec-unique-{number}"
    kind = rng.choice(("process_exec", "process_kprobe"))
    return {"event_id": f"{rng.getrandbits(48):012x}", "time": stamp(rng.randrange(30)), kind: {
        "process": {"docker": rng.choice(containers), "binary": binary, "arguments": arguments, "exec_id": exec_id}}}


def socket_event(rng, containers):
    return {"event_id": f"{rng.getrandbits(48):012x}", "time": stamp(rng.randrange(30)), "process_kprobe": {
        "function_name": "tcp_connect",
        "process": {"docker": rng.choice(containers), "binary": rng.choice(("/bin/bash", "/usr/bin/curl")),
                    "arguments": "-c x", "exec_id": f"s-{rng.randrange(1000)}"},
        "args": [{"sock_arg": {"daddr": f"10.0.0.{rng.randrange(1, 4)}", "dport": rng.randrange(1, 140),
                                 "saddr": "10.0.0.9", "sport": 40000}}]}}


def scenario(seed, commands=60, sockets=400):
    rng = random.Random(seed)
    containers = ["c1", "c2", "c3"]
    events = {e["event_id"]: e for e in
              [command_event(rng, i, containers) for i in range(commands)] +
              [socket_event(rng, containers) for _ in range(sockets)]}
    return rng, list(events.values())


def one_shot(events):
    ordered = sorted(events, key=lambda event: event["event_id"])
    return analyze_records((event["event_id"], event) for event in ordered)["alerts"]


def batches(rng, events):
    shuffled = events[:]
    rng.shuffle(shuffled)
    cuts = sorted(rng.sample(range(1, len(shuffled)), rng.randrange(1, min(12, len(shuffled)))))
    return [shuffled[a:b] for a, b in zip([0] + cuts, cuts + [len(shuffled)])]


@pytest.mark.parametrize("seed", range(40))
def test_any_batching_and_order_equals_the_one_shot_analysis(seed):
    rng, events = scenario(seed)
    state = WindowState(WINDOW_START)
    for batch in batches(rng, events):
        for event in batch:
            state.add(event["event_id"], event)
    assert json.dumps(state.alerts(), sort_keys=True) == json.dumps(one_shot(events), sort_keys=True)


@pytest.mark.parametrize("seed", range(10))
def test_state_survives_serialization_between_batches(seed):
    rng, events = scenario(seed + 100)
    state = WindowState(WINDOW_START)
    for batch in batches(rng, events):
        state = WindowState.from_json(json.loads(json.dumps(state.to_json())))
        for event in batch:
            state.add(event["event_id"], event)
    assert json.dumps(state.alerts(), sort_keys=True) == json.dumps(one_shot(events), sort_keys=True)


def test_the_scenarios_actually_exercise_every_rule():
    kinds = set()
    for seed in range(40):
        kinds.update(alert["rule_id"] for alert in one_shot(scenario(seed)[1]))
    assert {"network_fanout", "sensitive_access", "network_scan", "encoded_staging", "persistence"} <= kinds


def test_state_stays_small_for_a_scan_burst():
    rng = random.Random(7)
    state = WindowState(WINDOW_START)
    for number in range(20000):
        event = socket_event(rng, ["c1"])
        event["event_id"] = f"{number:012x}"
        state.add(event["event_id"], event)
    blob = json.dumps(state.to_json())
    assert len(blob) < 20000 * 12, "state must not grow like raw events (about 2 KB each)"


def _connect(event_id, offset, address, port):
    return {"event_id": event_id, "time": stamp(offset), "process_kprobe": {
        "function_name": "tcp_connect",
        "process": {"docker": "c1", "binary": "/bin/bash", "arguments": "-c x", "exec_id": "s"},
        "args": [{"sock_arg": {"daddr": address, "dport": port, "saddr": "10.0.0.9", "sport": 1}}]}}


def test_equal_peaks_pick_the_subwindow_of_the_lowest_event_id_in_any_order():
    # Two subwindows with 25 distinct ports each but a different number of target addresses.
    events = [_connect(f"b{n:03d}", 1, f"10.0.0.{n % 5}", 1000 + n) for n in range(25)]
    events += [_connect(f"a{n:03d}", 12, "10.0.0.1", 2000 + n) for n in range(25)]
    expected = json.dumps(one_shot(events), sort_keys=True)
    for seed in range(20):
        rng = random.Random(seed)
        state = WindowState(WINDOW_START)
        for batch in batches(rng, events):
            for event in batch:
                state.add(event["event_id"], event)
        assert json.dumps(state.alerts(), sort_keys=True) == expected
    assert json.loads(expected)[0]["details"]["distinct_targets"] == 1  # the "a" subwindow wins
