"""Mergeable aggregate of one fixed telemetry window.

``analyze_records`` recomputes a window from every event in it. This keeps only what the
alerts are made of, so adding a batch costs the size of the batch, not of the window:

* commands: the winning event per ``(rule, container, exec)``; the lowest ``event_id`` wins, so
  the result does not depend on the order or batching of arrival;
* connections: a count, the binaries, the 20 lowest event ids, and per 10-second subwindow the
  exact distinct ``(address, port)`` and address sets.

Feeding any partition of a window's events in any order gives the alerts that
``analyze_records`` gives for the same events sorted by ``event_id`` (property-tested).
"""

from __future__ import annotations

import bisect
import json
import re
from typing import Any

from .telemetry_rules import (
    _allowlisted_command, _command, _expected_flag_read, _parse_time, _socket,
    command_alert, load_policy, network_fanout_alert,
)

REFS = 20
EXAMPLES = 5


def _key(value: object) -> str:
    return json.dumps(value, separators=(",", ":"), sort_keys=True)


class WindowState:
    def __init__(self, start: int, policy: dict[str, Any] | None = None):
        self.start = start
        self.policy = policy or load_policy()
        self.commands: dict[str, list] = {}   # hit key -> [event_id, rule_id, container, text]
        self.sockets: dict[str, dict] = {}    # container -> aggregate
        self._matchers = None

    # ------------------------------------------------------------------ persistence
    def to_json(self) -> dict[str, Any]:
        return {"start": self.start, "commands": self.commands, "sockets": {
            container: {**group, "sub": {bucket: {"ports": sorted(sub["ports"]), "targets": sorted(sub["targets"]),
                                                  "first": sub["first"]} for bucket, sub in group["sub"].items()}}
            for container, group in self.sockets.items()}}

    @classmethod
    def from_json(cls, data: dict[str, Any], policy: dict[str, Any] | None = None) -> "WindowState":
        state = cls(data["start"], policy)
        state.commands = data["commands"]
        state.sockets = {
            container: {**group, "sub": {bucket: {"ports": set(sub["ports"]), "targets": set(sub["targets"]),
                                                  "first": sub["first"]} for bucket, sub in group["sub"].items()}}
            for container, group in data["sockets"].items()}
        return state

    # ------------------------------------------------------------------ ingest
    def _compiled(self):
        if self._matchers is None:
            self._matchers = (
                {rule_id: re.compile(rule["pattern"], re.IGNORECASE) for rule_id, rule in self.policy["command_rules"].items()},
                [re.compile(pattern, re.IGNORECASE) for pattern in self.policy["expected_flag_read_patterns"]])
        return self._matchers

    def add(self, event_id: str, event: dict[str, Any]) -> None:
        stamp = _parse_time(event.get("time"))
        if stamp is None:
            return
        socket = _socket(event)
        if socket:
            process, target = socket
            container = str(process["docker"])
            group = self.sockets.setdefault(container, {"count": 0, "binaries": [], "refs": [], "sub": {}})
            group["count"] += 1
            if process.get("binary", "") not in group["binaries"]:
                bisect.insort(group["binaries"], process.get("binary", ""))
            if event_id not in group["refs"]:
                bisect.insort(group["refs"], event_id)
                del group["refs"][REFS:]
            bucket = str(int(stamp.timestamp()) // self.policy["network_fanout"]["window_seconds"])
            sub = group["sub"].setdefault(bucket, {"ports": set(), "targets": set(), "first": event_id})
            sub["ports"].add(_key([target["daddr"], target["dport"]]))
            sub["targets"].add(_key(target["daddr"]))
            sub["first"] = min(sub["first"], event_id)
        command = _command(event)
        if not command:
            return
        process, _ = command
        text = f"{process.get('binary', '')} {process.get('arguments', '')}".strip()
        if _allowlisted_command(text, self.policy["allowlist"]["exact_or_substring"]):
            return
        rules, expected = self._compiled()
        for rule_id, matcher in rules.items():
            if not matcher.search(text):
                continue
            if rule_id == "sensitive_access" and _expected_flag_read(text, expected):
                continue
            exec_id = process.get("exec_id")
            hit = _key([rule_id, str(process["docker"]), str(exec_id) if exec_id else f"{self.start}:{text}"])
            held = self.commands.get(hit)
            if held is None or event_id < held[0]:
                self.commands[hit] = [event_id, rule_id, str(process["docker"]), text]

    # ------------------------------------------------------------------ alerts
    def alerts(self) -> list[dict[str, Any]]:
        policy, alerts = self.policy, []
        for container, group in self.sockets.items():
            peak = max(group["sub"].values(), key=lambda sub: (len(sub["ports"]), _Reverse(sub["first"])))
            alert = network_fanout_alert(policy, container, self.start, group["count"], group["refs"],
                                         group["binaries"], len(peak["ports"]), len(peak["targets"]))
            if alert:
                alerts.append(alert)
        groups: dict[tuple[str, str], list] = {}
        for event_id, rule_id, container, text in self.commands.values():
            groups.setdefault((rule_id, container), []).append((event_id, text))
        for (rule_id, container), winners in groups.items():
            winners.sort()
            examples: list[str] = []
            for _, text in winners:
                if len(examples) < EXAMPLES and text not in examples:
                    examples.append(text)
            alerts.append(command_alert(policy, rule_id, container, self.start,
                                        [event_id for event_id, _ in winners[:REFS]], len(winners), examples))
        alerts.sort(key=lambda item: (item["window_id"], item["rule_id"], item["id"]))
        return alerts


class _Reverse:
    """Orders strings descending, so ``max`` prefers the lowest event id among equal peaks."""
    def __init__(self, value):
        self.value = value

    def __lt__(self, other):
        return self.value > other.value

    def __eq__(self, other):
        return self.value == other.value
