#!/usr/bin/env python3
"""Publish the blue-team ledger to sysfield's B-score API.

The detector and ledger remain independent from the platform.  This module is
the narrow bridge between them: it polls a versioned ledger, maps each
checkpoint/competition scope to an authorized assignment context, and submits
the final deduction ratio as a versioned B-score command.  It never sends raw
alerts and never calculates thresholds.

With ``--campaign-id``, ``--team-id`` and ``--refresh-targets``, the publisher
reconciles the blue team's authorized targets each poll, including when the
ledger is unchanged.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import tempfile
import time
from dataclasses import dataclass
from decimal import Decimal, InvalidOperation, ROUND_HALF_UP
from http.client import HTTPException
from pathlib import Path
from typing import Any, Protocol
from urllib import error, parse, request


SCHEMA = "sysfield.blue-platform-publisher.v1"
DEFAULT_TOKEN_ENV = "SYSFIELD_BSCORE_TOKEN"


class PublisherError(RuntimeError):
    """A recoverable polling or publication failure."""


class MappingError(PublisherError):
    """The ledger contains a scored scope without a target mapping."""


class HttpError(PublisherError):
    """A platform HTTP response with a status code worth handling distinctly."""

    def __init__(self, status: int, message: str, retry_after: str = ""):
        super().__init__(f"HTTP {status}: {message}" if message else f"HTTP {status}")
        self.status = status
        self.message = message
        self.retry_after = retry_after


@dataclass(frozen=True)
class TargetBinding:
    binding_id: str
    scope: str
    assignment_id: str
    revision_id: str
    generation: int
    objective_key: str = ""

    @classmethod
    def from_json(cls, value: dict[str, Any], index: int) -> "TargetBinding":
        if not isinstance(value, dict):
            raise ValueError(f"targets[{index}] must be an object")
        binding_id = value.get("id") or value.get("checkpoint_id") or value.get("scope")
        scope = value.get("scope")
        if not isinstance(binding_id, str) or not binding_id.strip():
            raise ValueError(f"targets[{index}].id must be a non-empty string")
        if scope not in {"checkpoint", "competition"}:
            raise ValueError(f"targets[{index}].scope must be checkpoint or competition")
        required = {
            "assignment_id": value.get("assignment_id"),
            "scenario_revision_id": value.get("scenario_revision_id"),
        }
        if any(not isinstance(item, str) or not item.strip() for item in required.values()):
            raise ValueError(f"targets[{index}] requires assignment_id and scenario_revision_id")
        generation = value.get("generation")
        if isinstance(generation, bool) or not isinstance(generation, int) or generation < 0:
            raise ValueError(f"targets[{index}].generation must be a non-negative integer")
        objective_key = value.get("objective_key", "")
        if not isinstance(objective_key, str) or len(objective_key) > 128:
            raise ValueError(f"targets[{index}].objective_key must be a string of at most 128 characters")
        if scope == "competition" and objective_key:
            raise ValueError("competition target cannot have objective_key")
        if scope == "checkpoint" and not objective_key:
            objective_key = binding_id
        return cls(
            binding_id=binding_id,
            scope=scope,
            assignment_id=required["assignment_id"],
            revision_id=required["scenario_revision_id"],
            generation=generation,
            objective_key=objective_key,
        )


def load_target_map(path: Path) -> dict[tuple[str, str], TargetBinding]:
    """Load ``{"targets": [...]}`` and index it by scope/id."""
    value = json.loads(path.read_text(encoding="utf-8"))
    rows = value.get("targets") if isinstance(value, dict) else value
    if not isinstance(rows, list) or not rows:
        raise ValueError("target map must contain a non-empty targets array")
    out: dict[tuple[str, str], TargetBinding] = {}
    for index, row in enumerate(rows):
        binding = TargetBinding.from_json(row, index)
        key = (binding.scope, binding.binding_id)
        if key in out:
            raise ValueError(f"duplicate target mapping: {binding.scope}/{binding.binding_id}")
        out[key] = binding
    return out


class Transport(Protocol):
    def get_json(self, url: str, version: int) -> dict[str, Any]: ...

    def get_authorized(self, url: str, token: str) -> tuple[int, dict[str, Any]]: ...

    def post_json(self, url: str, token: str, payload: dict[str, Any]) -> dict[str, Any]: ...


class HttpTransport:
    def __init__(self, timeout: float = 10.0):
        if timeout <= 0:
            raise ValueError("timeout must be positive")
        self.timeout = timeout

    def _read(self, req: request.Request) -> dict[str, Any]:
        try:
            try:
                with request.urlopen(req, timeout=self.timeout) as response:
                    if not 200 <= response.status < 300:
                        raise HttpError(response.status, "unexpected response status")
                    body = response.read()
            except error.HTTPError as exc:
                with exc:
                    text = exc.read(4096).decode("utf-8", errors="replace")
                try:
                    value = json.loads(text)
                except json.JSONDecodeError:
                    value = None
                message = None
                if isinstance(value, dict):
                    message = value.get("error") or value.get("detail")
                retry_after = exc.headers.get("Retry-After", "") if exc.headers else ""
                raise HttpError(exc.code, (message if isinstance(message, str) else text)[:500], retry_after) from exc
        except (HTTPException, OSError) as exc:
            raise PublisherError(f"HTTP request failed: {str(exc) or type(exc).__name__}") from exc
        try:
            value = json.loads(body)
        except (ValueError, UnicodeError) as exc:
            raise PublisherError("HTTP response was not JSON") from exc
        if not isinstance(value, dict):
            raise PublisherError("HTTP response must be a JSON object")
        return value

    def get_json(self, url: str, version: int) -> dict[str, Any]:
        query = parse.urlencode({"version": str(version)})
        separator = "&" if "?" in url else "?"
        return self._read(request.Request(f"{url}{separator}{query}", method="GET"))

    def get_authorized(self, url: str, token: str) -> tuple[int, dict[str, Any]]:
        return 200, self._read(request.Request(url, method="GET", headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/json",
        }))

    def post_json(self, url: str, token: str, payload: dict[str, Any]) -> dict[str, Any]:
        body = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        req = request.Request(url, data=body, method="POST", headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/json",
            "Accept": "application/json",
        })
        return self._read(req)


class FileOrHttpLedger:
    def __init__(self, *, url: str | None = None, path: Path | None = None, transport: Transport | None = None):
        if (url is None) == (path is None):
            raise ValueError("provide exactly one of ledger url or ledger file")
        self.url = url
        self.path = path
        self.transport = transport or HttpTransport()

    def load(self, version: int) -> dict[str, Any]:
        if self.path is not None:
            value = json.loads(self.path.read_text(encoding="utf-8"))
        else:
            value = self.transport.get_json(self.url or "", version)
        if not isinstance(value, dict) or value.get("schema") != "sysfield.blue-penalty-ledger.v1":
            raise PublisherError("invalid blue penalty ledger schema")
        return value


def _bps(ratio: object) -> int:
    if isinstance(ratio, bool) or not isinstance(ratio, (int, float, str)):
        raise PublisherError("ledger penalty_ratio must be numeric")
    try:
        value = Decimal(str(ratio))
    except (InvalidOperation, ValueError) as exc:
        raise PublisherError("ledger penalty_ratio must be numeric") from exc
    if not value.is_finite():
        raise PublisherError("ledger penalty_ratio must be finite")
    if value < 0 or value > 1:
        raise PublisherError("ledger penalty_ratio must be between 0 and 1")
    result = int((value * Decimal(10000)).quantize(Decimal("1"), rounding=ROUND_HALF_UP))
    return min(10000, max(0, result))


def _compose_bps(business_bps: int, behavior_bps: int) -> int:
    """Stack a flag-level business deduction with the environment-wide behavior one.

    The B board replaces the environment default for any objective that has its
    own ratio, so the publisher must send the combined ratio for such objectives.
    The score kept is multiplicative: flag * (1 - business) * (1 - behavior).
    """
    kept = (10000 - business_bps) * (10000 - behavior_bps)
    return 10000 - (kept + 5000) // 10000


def _digest(value: object) -> str:
    return hashlib.sha256(json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def _request_id(campaign_id: str, team_id: str, binding: TargetBinding, version: int) -> str:
    # The binding target context is part of the idempotency key: a reset that
    # changes generation/revision must produce a new instruction, while an
    # identical retry still attains the same key. This also lets a refreshed
    # target map re-submit the same ledger version without tripping the
    # platform's "same request_id, different payload" conflict on a stale
    # generation.
    raw = f"{campaign_id}\0{team_id}\0{binding.scope}\0{binding.binding_id}\0{binding.assignment_id}\0{binding.revision_id}\0{binding.generation}\0{version}".encode()
    return "blue-ledger-" + hashlib.sha256(raw).hexdigest()[:48]


def _reason_text(entry: dict[str, Any]) -> str:
    reasons = entry.get("reasons", {})
    if not isinstance(reasons, dict):
        return ""
    # Tier codes stay stable while the evidence count grows within a tier.
    return "; ".join(sorted(reasons))[:500]


class BScorePublisher:
    def __init__(
        self,
        ledger: FileOrHttpLedger,
        platform_url: str,
        token: str,
        target_map: dict[tuple[str, str], TargetBinding],
        state_path: Path,
        *,
        transport: Transport | None = None,
        final_only: bool = False,
        campaign_id: str | None = None,
        team_id: str | None = None,
        refresh_targets: bool = False,
    ):
        if not platform_url.strip():
            raise ValueError("platform_url must be non-empty")
        if not token:
            raise ValueError("platform token must be non-empty")
        if not target_map:
            raise ValueError("target map must not be empty")
        self.ledger = ledger
        self.platform_url = platform_url.rstrip("/")
        if self.platform_url.endswith("/v1/scoring-adjustments"):
            self.base_url = self.platform_url[: -len("/v1/scoring-adjustments")]
        else:
            self.base_url = self.platform_url.rstrip("/")
            self.platform_url = self.base_url + "/v1/scoring-adjustments"
        self.token = token
        self.target_map = target_map
        self.state_path = state_path
        self.transport = transport or HttpTransport()
        self.final_only = final_only
        self.campaign_id = campaign_id
        self.team_id = team_id
        if refresh_targets and not (campaign_id and team_id):
            raise ValueError("target refresh requires campaign and blue team IDs")
        self.refresh_targets = refresh_targets
        self.retry_at = 0.0

    def _targets_endpoint(self) -> str | None:
        if not self.campaign_id:
            return None
        return f"{self.base_url}/v1/campaigns/{parse.quote(self.campaign_id, safe='')}/b-score/targets"

    def _load_state(self) -> dict[str, Any]:
        if not self.state_path.exists():
            return {"schema": SCHEMA, "ledger_version": 0, "published": {}}
        value = json.loads(self.state_path.read_text(encoding="utf-8"))
        if not isinstance(value, dict) or value.get("schema") != SCHEMA:
            raise PublisherError("invalid publisher state schema")
        value.setdefault("ledger_version", 0)
        value.setdefault("published", {})
        return value

    def _save_state(self, value: dict[str, Any]) -> None:
        self.state_path.parent.mkdir(parents=True, exist_ok=True)
        fd, name = tempfile.mkstemp(prefix=self.state_path.name + ".", dir=self.state_path.parent, text=True)
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as stream:
                json.dump(value, stream, ensure_ascii=False, indent=2)
                stream.write("\n")
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(name, self.state_path)
        finally:
            if os.path.exists(name):
                os.unlink(name)

    def _commands(self, ledger: dict[str, Any], targets: dict[tuple[str, str], TargetBinding],
                  errors: list[str] | None = None) -> list[tuple[TargetBinding, dict[str, Any], str]]:
        version = ledger.get("version")
        if isinstance(version, bool) or not isinstance(version, int) or version < 1:
            return []
        campaign_id = ledger["campaign_id"]
        team_id = ledger["team_id"]
        out: list[tuple[TargetBinding, dict[str, Any], str]] = []
        checkpoints = ledger.get("checkpoints", {})
        if not isinstance(checkpoints, dict):
            raise PublisherError("ledger checkpoints must be an object")
        competition = ledger.get("competition", {})
        if not isinstance(competition, dict):
            raise PublisherError("ledger competition must be an object")
        touched = bool(competition.get("windows")) or competition.get("base_score") is not None
        touched = touched or bool(competition.get("finalized")) or float(competition.get("penalty_ratio", 0)) > 0
        publish_competition = touched and not (self.final_only and not competition.get("finalized", False))
        # Behavior only stacks onto flags once it is actually published.
        behavior_bps = _bps(competition.get("penalty_ratio", 0)) if publish_competition else 0
        for checkpoint_id, entry in checkpoints.items():
            binding = targets.get(("checkpoint", checkpoint_id))
            if binding is None:
                message = f"missing checkpoint target mapping: {checkpoint_id}"
                if errors is None:
                    raise MappingError(message)
                errors.append(message)
                continue
            if not isinstance(entry, dict):
                raise PublisherError(f"invalid checkpoint entry: {checkpoint_id}")
            payload = self._payload(ledger, binding, version, entry, behavior_bps, competition)
            out.append((binding, payload, _digest(payload)))
        if not publish_competition:
            return out
        competition_bindings = [
            binding for (scope, _), binding in targets.items() if scope == "competition"
        ]
        if not competition_bindings:
            message = "missing competition target mapping: competition"
            if errors is None:
                raise MappingError(message)
            errors.append(message)
        for binding in sorted(competition_bindings, key=lambda item: item.binding_id):
            payload = self._payload(ledger, binding, version, competition)
            out.append((binding, payload, _digest(payload)))
        return out

    def _payload(
        self,
        ledger: dict[str, Any],
        binding: TargetBinding,
        version: int,
        entry: dict[str, Any],
        behavior_bps: int = 0,
        competition: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        bps = _bps(entry.get("penalty_ratio", 0))
        if binding.scope == "checkpoint":
            # An objective ratio replaces the environment default on the platform,
            # so it must already contain the environment-wide behavior deduction.
            bps = _compose_bps(bps, behavior_bps)
        payload: dict[str, Any] = {
            "request_id": _request_id(ledger["campaign_id"], ledger["team_id"], binding, version),
            "assignment_id": binding.assignment_id,
            "scenario_revision_id": binding.revision_id,
            "generation": binding.generation,
            "version": version,
            "deduction_basis_points": bps,
        }
        if binding.objective_key:
            payload["objective_key"] = binding.objective_key
        reason = _reason_text(entry)
        if binding.scope == "checkpoint" and behavior_bps and competition:
            behavior_reason = _reason_text(competition)
            reason = "; ".join(part for part in (reason, behavior_reason) if part)[:500]
        if reason:
            payload["reason"] = reason
        return payload

    def publish_once(self) -> dict[str, Any]:
        state = self._load_state()
        ledger = self.ledger.load(int(state.get("ledger_version", 0)))
        if self.campaign_id and ledger.get("campaign_id") != self.campaign_id:
            raise PublisherError("ledger campaign does not match publisher campaign")
        if self.team_id and ledger.get("team_id") != self.team_id:
            raise PublisherError("ledger team does not match publisher blue team")
        version = ledger.get("version", 0)
        if type(version) is not int or version < 0:
            raise PublisherError("invalid ledger version")
        result: dict[str, Any] = {"ledger_version": version, "submitted": [], "unchanged": [], "errors": []}
        if time.monotonic() < self.retry_at:
            result["errors"].append("platform rate limited; retry deferred")
            return result
        targets = self._refresh_target_map() if self.refresh_targets else self.target_map
        if version == 0:
            return result
        refreshed = False
        failed: dict[str, str] = {}
        while True:
            mapping_errors: list[str] = []
            commands = self._commands(ledger, targets, mapping_errors if self.refresh_targets else None)
            retry = False
            for binding, payload, digest in commands:
                key = f"{binding.scope}:{binding.binding_id}"
                if digest in failed:
                    continue
                if state["published"].get(key, {}).get("digest") == digest:
                    if key not in result["unchanged"] and not any(row["target"] == key for row in result["submitted"]):
                        result["unchanged"].append(key)
                    continue
                try:
                    response = self.transport.post_json(self.platform_url, self.token, payload)
                    if (response.get("request_id") != payload["request_id"]
                            or response.get("request_version") != version
                            or type(response.get("accepted_version")) is not int
                            or response["accepted_version"] < version):
                        raise PublisherError("invalid scoring adjustment receipt")
                except PublisherError as exc:
                    if not self.refresh_targets:
                        raise
                    if (isinstance(exc, HttpError) and exc.status == 409
                            and exc.message == "adjustment target context conflict" and not refreshed):
                        refreshed = True
                        try:
                            new_targets = self._refresh_target_map()
                        except PublisherError as refresh_error:
                            result["errors"].append(f"{key}: {exc}; target refresh failed: {refresh_error}")
                            return result
                        if new_targets.get((binding.scope, binding.binding_id)) == binding:
                            failed[digest] = f"{key}: {exc}"
                        targets = new_targets
                        retry = True
                        break
                    failed[digest] = f"{key}: {exc}"
                    if isinstance(exc, HttpError) and exc.status in {401, 403, 429}:
                        if exc.status == 429 and exc.retry_after.isascii() and exc.retry_after.isdecimal():
                            self.retry_at = time.monotonic() + int(exc.retry_after[:10])
                        break
                    continue
                state["published"][key] = {
                    "version": version,
                    "digest": digest,
                    "request_id": payload["request_id"],
                    "accepted_version": response["accepted_version"],
                    "applied_version": response.get("applied_version"),
                }
                self._save_state(state)
                result["submitted"].append({"target": key, "response": response})
            if not retry:
                result["errors"].extend(mapping_errors)
                result["errors"].extend(failed.values())
                break
        if not result["errors"] and state["ledger_version"] != version:
            state["ledger_version"] = version
            self._save_state(state)
        return result

    def publish_with_refresh(self) -> dict[str, Any]:
        return self.publish_once()

    def _refresh_target_map(self) -> dict[tuple[str, str], TargetBinding]:
        endpoint = self._targets_endpoint()
        targets: dict[tuple[str, str], TargetBinding] = {}
        contexts: dict[str, tuple[TargetBinding, list[str]]] = {}
        after = ""
        while True:
            url = endpoint + "?" + parse.urlencode({"limit": 100, **({"after": after} if after else {})})
            code, page = self.transport.get_authorized(url, self.token)
            if code != 200:
                raise HttpError(code, "target context unavailable")
            if page.get("campaign_id") != self.campaign_id or page.get("blue_team_id") != self.team_id:
                raise PublisherError("target context does not match publisher campaign and blue team")
            rows = page.get("targets")
            if not isinstance(rows, list):
                raise PublisherError("target context response has no targets array")
            for row in rows:
                if not isinstance(row, dict) or row.get("blue_team_id") != self.team_id:
                    raise PublisherError("target context contains a target outside the publisher blue team")
                try:
                    assignment_id = row["assignment_id"]
                    binding = TargetBinding.from_json({**row, "id": assignment_id, "scope": "competition"}, 0)
                except (KeyError, ValueError) as exc:
                    raise PublisherError(f"invalid assignment context: {exc}") from exc
                objectives = row.get("objective_keys")
                aliases = row.get("previous_assignment_ids", [])
                for values in (objectives, aliases):
                    if not isinstance(values, list) or any(not isinstance(value, str) or not value for value in values):
                        raise PublisherError("invalid objective keys or assignment aliases in target context")
                key = ("competition", assignment_id)
                if key in targets:
                    raise PublisherError("duplicate assignment in target context")
                targets[key] = binding
                for assignment in [assignment_id, *aliases]:
                    if assignment in contexts:
                        raise PublisherError("ambiguous assignment alias in target context")
                    contexts[assignment] = (binding, objectives)
            next_after = page.get("next", "")
            if next_after == "":
                break
            if not isinstance(next_after, str) or next_after <= after or not rows or next_after != rows[-1]["assignment_id"]:
                raise PublisherError("invalid target pagination cursor")
            after = next_after
        for key, binding in self.target_map.items():
            if binding.scope != "checkpoint" or binding.assignment_id not in contexts:
                continue
            current, objectives = contexts[binding.assignment_id]
            if binding.objective_key in objectives:
                targets[key] = TargetBinding(binding.binding_id, binding.scope, current.assignment_id,
                                             current.revision_id, current.generation, binding.objective_key)
        return targets


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--ledger-url", help="ledger GET endpoint, usually /v1/blue/penalty")
    source.add_argument("--ledger-file", type=Path, help="local ledger JSON, useful for offline replay")
    parser.add_argument("--platform-url", required=True, help="sysfield base URL or /v1/scoring-adjustments")
    parser.add_argument("--token-env", default=DEFAULT_TOKEN_ENV)
    parser.add_argument("--target-map", type=Path, required=True)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--interval", type=float, default=30.0)
    parser.add_argument("--timeout", type=float, default=10.0)
    parser.add_argument("--final-only", action="store_true", help="publish competition scope only after finalize=true")
    parser.add_argument("--campaign-id", help="platform campaign id, enables reading /v1/campaigns/{id}/b-score/targets")
    parser.add_argument("--team-id", help="blue team ID in the ledger and scoring credential")
    parser.add_argument("--refresh-targets", action="store_true", help="reconcile the blue team's scoring targets each poll")
    parser.add_argument("--once", action="store_true")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    if args.interval <= 0 or args.timeout <= 0:
        raise SystemExit("--interval and --timeout must be positive")
    if args.refresh_targets and not (args.campaign_id and args.team_id):
        raise SystemExit("--refresh-targets requires --campaign-id and --team-id")
    token = os.environ.get(args.token_env, "")
    if not token:
        raise SystemExit(f"missing platform token environment variable: {args.token_env}")
    transport = HttpTransport(args.timeout)
    ledger = FileOrHttpLedger(url=args.ledger_url, path=args.ledger_file, transport=transport)
    publisher = BScorePublisher(
        ledger,
        args.platform_url,
        token,
        load_target_map(args.target_map),
        args.state,
        transport=transport,
        final_only=args.final_only,
        campaign_id=args.campaign_id,
        team_id=args.team_id,
        refresh_targets=args.refresh_targets,
    )
    while True:
        try:
            result = publisher.publish_once()
            print(json.dumps(result, ensure_ascii=False, sort_keys=True))
            if args.once:
                return int(bool(result["errors"]))
        except (PublisherError, OSError, ValueError, KeyError) as exc:
            print(json.dumps({"error": str(exc) or type(exc).__name__}, ensure_ascii=False))
            if args.once:
                return 1
        time.sleep(args.interval)


if __name__ == "__main__":
    raise SystemExit(main())
