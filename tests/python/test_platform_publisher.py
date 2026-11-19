import io
import json
from urllib import error, request
from urllib.parse import parse_qs, urlsplit

import pytest

from scripts.blue_team.penalty_contract import apply_window, new_ledger
from scripts.blue_team.platform_publisher import (
    BScorePublisher,
    FileOrHttpLedger,
    HttpError,
    HttpTransport,
    MappingError,
    PublisherError,
    TargetBinding,
    _bps,
)


class FakeTransport:
    def __init__(self, ledger):
        self.ledger = ledger
        self.posts = []

    def get_json(self, _url, _version):
        return self.ledger

    def get_authorized(self, _url, _token):
        return 403, {}

    def post_json(self, _url, _token, payload):
        self.posts.append(payload)
        return {
            "request_id": payload["request_id"],
            "request_version": payload["version"],
            "accepted_version": payload["version"],
            "applied_version": payload["version"] - 1,
        }


def alert(index, *, category="scan", source="business", checkpoint_id="flag-1"):
    return {
        "id": f"alert-{index}",
        "source": source,
        "category": category,
        "severity": "medium",
        "window_id": f"{category}:{index}",
        "window_seconds": {"scan": 10, "behavior": 30}[category],
        "dedup_key": f"dedup:{index}",
        **({"checkpoint_id": checkpoint_id} if source == "business" else {}),
    }


def make_ledger():
    ledger = new_ledger("campaign", "team")
    ledger, _ = apply_window(
        ledger,
        alerts=[alert(i) for i in range(3)],
        window_id="scan:1",
        scope="checkpoint",
        checkpoint_id="flag-1",
        checkpoint_score=100,
    )
    ledger, _ = apply_window(
        ledger,
        alerts=[alert(999, category="behavior", source="telemetry")],
        window_id="behavior:1",
        scope="competition",
        competition_base_score=1000,
    )
    return ledger


def bindings():
    return {
        ("checkpoint", "flag-1"): TargetBinding("flag-1", "checkpoint", "a-1", "rev-1", 2, "flag-1"),
        ("competition", "competition"): TargetBinding("competition", "competition", "a-1", "rev-1", 2),
    }


def test_bps_uses_decimal_half_up_and_bounds():
    assert _bps("0.075") == 750
    assert _bps(0) == 0
    assert _bps(1) == 10000
    with pytest.raises(PublisherError):
        _bps(1.01)


def test_publisher_maps_checkpoint_to_objective_and_is_idempotent(tmp_path):
    ledger = make_ledger()
    transport = FakeTransport(ledger)
    publisher = BScorePublisher(
        FileOrHttpLedger(url="http://ledger/v1/blue/penalty", transport=transport),
        "http://sysfield",
        "secret",
        bindings(),
        tmp_path / "publisher.json",
        transport=transport,
    )
    first = publisher.publish_once()
    assert {row["target"] for row in first["submitted"]} == {"checkpoint:flag-1", "competition:competition"}
    assert transport.posts[0]["objective_key"] == "flag-1"
    assert transport.posts[0]["deduction_basis_points"] == 500
    assert "objective_key" not in transport.posts[1]
    second = publisher.publish_once()
    assert second["submitted"] == []
    assert len(transport.posts) == 2
    saved = json.loads((tmp_path / "publisher.json").read_text())
    assert saved["ledger_version"] == 1


def stacked_ledger():
    ledger = new_ledger("campaign", "team")
    for flag, count in (("flag-1", 101), ("flag-2", 1)):
        ledger, _ = apply_window(
            ledger,
            alerts=[alert(f"{flag}-{i}", checkpoint_id=flag) for i in range(count)],
            window_id=f"scan:{flag}",
            scope="checkpoint",
            checkpoint_id=flag,
            checkpoint_score=100,
        )
    ledger, _ = apply_window(
        ledger,
        alerts=[alert(f"b-{i}", category="behavior", source="telemetry") for i in range(5)],
        window_id="behavior:1",
        scope="competition",
        competition_base_score=1000,
    )
    assert ledger["competition"]["penalty_ratio"] == 0.05
    return ledger


def stacked_bindings():
    value = bindings()
    value[("checkpoint", "flag-2")] = TargetBinding("flag-2", "checkpoint", "a-1", "rev-1", 2, "flag-2")
    return value


def publish_stacked(tmp_path, *, final_only=False):
    transport = FakeTransport(stacked_ledger())
    publisher = BScorePublisher(
        FileOrHttpLedger(url="http://ledger", transport=transport),
        "http://sysfield",
        "secret",
        stacked_bindings(),
        tmp_path / "publisher.json",
        transport=transport,
        final_only=final_only,
    )
    publisher.publish_once()
    return {post.get("objective_key", "<env>"): post for post in transport.posts}


def test_flag_business_deduction_stacks_with_environment_behavior(tmp_path):
    posts = publish_stacked(tmp_path)
    # 1 - (1 - 10%) * (1 - 5%) = 14.5%
    assert posts["flag-1"]["deduction_basis_points"] == 1450
    # A checkpoint with 0% business must still carry the behavior deduction.
    assert posts["flag-2"]["deduction_basis_points"] == 500
    assert posts["<env>"]["deduction_basis_points"] == 500


def test_behavior_is_not_stacked_before_final_when_final_only(tmp_path):
    posts = publish_stacked(tmp_path, final_only=True)
    assert posts["flag-1"]["deduction_basis_points"] == 1000
    assert posts["flag-2"]["deduction_basis_points"] == 0
    assert "<env>" not in posts


def test_missing_mapping_fails_closed(tmp_path):
    transport = FakeTransport(make_ledger())
    publisher = BScorePublisher(
        FileOrHttpLedger(url="http://ledger", transport=transport),
        "http://sysfield",
        "secret",
        {("competition", "competition"): bindings()[("competition", "competition")]},
        tmp_path / "publisher.json",
        transport=transport,
    )
    with pytest.raises(MappingError, match="flag-1"):
        publisher.publish_once()


def test_competition_ratio_can_be_published_to_each_assignment(tmp_path):
    transport = FakeTransport(make_ledger())
    target_bindings = bindings()
    target_bindings.pop(("competition", "competition"))
    target_bindings[("competition", "a-1")] = TargetBinding("a-1", "competition", "a-1", "rev-1", 2)
    target_bindings[("competition", "a-2")] = TargetBinding("a-2", "competition", "a-2", "rev-1", 2)
    publisher = BScorePublisher(
        FileOrHttpLedger(url="http://ledger", transport=transport),
        "http://sysfield", "secret", target_bindings, tmp_path / "publisher.json", transport=transport,
    )
    result = publisher.publish_once()
    assert {row["target"] for row in result["submitted"]} == {
        "checkpoint:flag-1", "competition:a-1", "competition:a-2",
    }


def target_row(assignment_id="a-1", *, objectives=(), generation=3, **overrides):
    return {
        "assignment_id": assignment_id,
        "blue_team_id": "team",
        "scenario_revision_id": "rev-current",
        "generation": generation,
        "objective_keys": list(objectives),
        "accepted_version": 0,
        "applied_version": 0,
        **overrides,
    }


def target_page(*rows, **overrides):
    return {"campaign_id": "campaign", "blue_team_id": "team", "targets": list(rows), **overrides}


def command_key(payload):
    if "objective_key" in payload:
        return f"checkpoint:{payload['objective_key']}"
    return f"competition:{payload['assignment_id']}"


def submitted_keys(result):
    keys = [row["target"] for row in result["submitted"]]
    assert len(keys) == len(set(keys))
    return set(keys)


class ScopedTransport(FakeTransport):
    def __init__(self, pages, *, before_post=None, ledger=None):
        super().__init__(make_ledger() if ledger is None else ledger)
        self.pages = iter(pages)
        self.before_post = before_post
        self.events = []

    def get_authorized(self, url, token):
        endpoint = urlsplit(url)
        assert (endpoint.netloc, endpoint.path) == ("sysfield", "/v1/campaigns/campaign/b-score/targets")
        assert token == "secret"
        cursor = parse_qs(endpoint.query).get("after", [""])
        assert len(cursor) == 1
        self.events.append(("GET", cursor[0]))
        return 200, next(self.pages)

    def post_json(self, url, token, payload):
        self.events.append(("POST", command_key(payload)))
        if self.before_post is not None:
            self.before_post(payload)
        return super().post_json(url, token, payload)


def scoped_publisher(tmp_path, transport, *, target_map=None, campaign_id="campaign", team_id="team"):
    return BScorePublisher(
        FileOrHttpLedger(url="http://ledger", transport=transport),
        "http://sysfield", "secret", bindings() if target_map is None else target_map,
        tmp_path / "publisher.json", transport=transport,
        campaign_id=campaign_id, team_id=team_id, refresh_targets=True,
    )


@pytest.mark.parametrize("missing_id", ["campaign_id", "team_id"])
def test_scoped_refresh_requires_campaign_and_team_ids(tmp_path, missing_id):
    with pytest.raises(ValueError):
        scoped_publisher(tmp_path, ScopedTransport([]), **{missing_id: None})


@pytest.mark.parametrize("entry_point", ["publish_once", "publish_with_refresh"])
def test_scoped_publish_reads_all_target_pages_before_posting(tmp_path, entry_point):
    first_id = "a-0+page"
    transport = ScopedTransport([
        target_page(target_row(first_id), next=first_id),
        target_page(target_row(objectives=["flag-1"])),
    ])
    publisher = scoped_publisher(tmp_path, transport)

    result = getattr(publisher, entry_point)()

    expected = {"checkpoint:flag-1", f"competition:{first_id}", "competition:a-1"}
    assert result["errors"] == []
    assert submitted_keys(result) == expected
    assert transport.events[:2] == [("GET", ""), ("GET", first_id)]
    assert len(transport.events[2:]) == len(expected)
    assert set(transport.events[2:]) == {("POST", key) for key in expected}
    assert all(post["generation"] == 3 and post["scenario_revision_id"] == "rev-current"
               for post in transport.posts)


def test_scoped_publish_reads_targets_before_any_ledger_updates(tmp_path):
    transport = ScopedTransport([target_page()], ledger=new_ledger("campaign", "team"))

    result = scoped_publisher(tmp_path, transport).publish_once()

    assert result["ledger_version"] == 0
    assert result["errors"] == []
    assert result["submitted"] == []
    assert transport.events == [("GET", "")]


def test_scoped_publish_reconciles_membership_with_unchanged_ledger(tmp_path):
    original = target_row(objectives=["flag-1"])
    current_page = target_page(original, target_row("a-3"))
    transport = ScopedTransport([
        target_page(original, target_row("a-2")), current_page, current_page,
    ])
    publisher = scoped_publisher(tmp_path, transport)

    first = publisher.publish_once()
    assert first["errors"] == []
    assert submitted_keys(first) == {"checkpoint:flag-1", "competition:a-1", "competition:a-2"}

    transport.events.clear()
    second = publisher.publish_once()
    assert second["errors"] == []
    assert second["ledger_version"] == first["ledger_version"]
    assert submitted_keys(second) == {"competition:a-3"}
    assert set(second["unchanged"]) == {"checkpoint:flag-1", "competition:a-1"}
    assert transport.events == [("GET", ""), ("POST", "competition:a-3")]

    # Advance the version so a retained stale binding could not be masked by deduplication.
    transport.ledger = {**transport.ledger, "version": first["ledger_version"] + 1}
    third = publisher.publish_once()
    assert third["errors"] == []
    assert submitted_keys(third) == {"checkpoint:flag-1", "competition:a-1", "competition:a-3"}


@pytest.mark.parametrize("field,bad_value", [("campaign_id", "other"), ("team_id", "other")])
def test_scoped_publish_rejects_ledger_scope_mismatch(tmp_path, field, bad_value):
    transport = ScopedTransport([], ledger={**make_ledger(), field: bad_value})
    with pytest.raises(PublisherError):
        scoped_publisher(tmp_path, transport).publish_once()
    assert transport.events == []


@pytest.mark.parametrize("location,field,bad_value", [
    ("page", "campaign_id", "other"),
    ("page", "campaign_id", None),
    ("page", "blue_team_id", "other"),
    ("page", "blue_team_id", None),
    ("row", "blue_team_id", "other"),
    ("row", "blue_team_id", None),
    ("row", "objective_keys", "flag-1"),
    ("row", "objective_keys", None),
    ("row", "previous_assignment_ids", "a-1"),
])
def test_scoped_publish_rejects_invalid_later_page_before_posting(tmp_path, location, field, bad_value):
    row = target_row("a-2", previous_assignment_ids=[])
    later_page = target_page(row)
    invalid = later_page if location == "page" else row
    if bad_value is None:
        del invalid[field]
    else:
        invalid[field] = bad_value
    transport = ScopedTransport([
        target_page(target_row(objectives=["flag-1"]), next="a-1"), later_page,
    ])

    with pytest.raises(PublisherError):
        scoped_publisher(tmp_path, transport).publish_once()
    assert transport.events == [("GET", ""), ("GET", "a-1")]


@pytest.mark.parametrize("recognized,objectives,checkpoint_published", [
    pytest.param(True, ["platform-flag-1"], True, id="explicit-alias"),
    pytest.param(False, ["platform-flag-1"], False, id="unrecognized-replacement"),
    pytest.param(True, ["flag-1"], False, id="missing-platform-objective"),
])
def test_scoped_checkpoint_requires_assignment_lineage_and_objective(
    tmp_path, recognized, objectives, checkpoint_published,
):
    lineage = {"previous_assignment_ids": ["a-1"]} if recognized else {}
    transport = ScopedTransport(
        [target_page(target_row("a-2", objectives=objectives, **lineage),
                     target_row("a-3", objectives=["flag-2"]))],
        ledger=stacked_ledger(),
    )
    target_map = {
        ("checkpoint", "flag-1"): TargetBinding("flag-1", "checkpoint", "a-1", "rev-1", 2, "platform-flag-1"),
        ("checkpoint", "flag-2"): TargetBinding("flag-2", "checkpoint", "a-3", "rev-1", 2, "flag-2"),
    }

    result = scoped_publisher(tmp_path, transport, target_map=target_map).publish_once()

    expected = {"checkpoint:flag-2", "competition:a-2", "competition:a-3"}
    if checkpoint_published:
        assert result["errors"] == []
        expected.add("checkpoint:flag-1")
        post, = [post for post in transport.posts if post.get("objective_key") == "platform-flag-1"]
        assert (post["assignment_id"], post["scenario_revision_id"], post["generation"]) == ("a-2", "rev-current", 3)
    else:
        assert len(result["errors"]) == 1
        assert "flag-1" in str(result["errors"][0])
        assert {post.get("objective_key") for post in transport.posts} == {None, "flag-2"}
    assert submitted_keys(result) == expected


TARGET_CONFLICT = "adjustment target context conflict"


@pytest.mark.parametrize("refreshed_generation,keep_failing", [
    pytest.param(4, False, id="changed-target-retried"),
    pytest.param(3, False, id="only-unrelated-target-changed"),
    pytest.param(4, True, id="no-second-refresh"),
])
def test_target_context_conflict_refreshes_once_and_retries_only_changed_target(
    tmp_path, refreshed_generation, keep_failing,
):
    checkpoint_attempts = []

    def reject_stale_checkpoint(payload):
        if payload.get("objective_key") == "flag-1":
            checkpoint_attempts.append(payload)
            if payload["generation"] == 3 or keep_failing:
                raise HttpError(409, TARGET_CONFLICT)

    transport = ScopedTransport([
        target_page(target_row(objectives=["flag-1"]), target_row("a-2", generation=3)),
        target_page(target_row(objectives=["flag-1"], generation=refreshed_generation),
                    target_row("a-2", generation=5)),
    ], before_post=reject_stale_checkpoint)

    result = scoped_publisher(tmp_path, transport, target_map={
        ("checkpoint", "flag-1"): bindings()[("checkpoint", "flag-1")],
    }).publish_once()

    assert transport.events.count(("GET", "")) == 2
    assert transport.events[0] == ("GET", "")
    assert transport.events.index(("POST", "checkpoint:flag-1")) < transport.events.index(("GET", ""), 1)
    expected_generations = [3, 4] if refreshed_generation == 4 else [3]
    assert [post["generation"] for post in checkpoint_attempts] == expected_generations
    if len(checkpoint_attempts) == 2:
        first, retry = checkpoint_attempts
        assert retry["version"] == first["version"]
        assert retry["request_id"] != first["request_id"]

    expected = {"competition:a-1", "competition:a-2"}
    if refreshed_generation == 4 and not keep_failing:
        expected.add("checkpoint:flag-1")
        assert result["errors"] == []
    else:
        assert len(result["errors"]) == 1
        assert TARGET_CONFLICT in str(result["errors"][0])
    assert submitted_keys(result) == expected


def test_version_conflict_preserves_each_receipt_and_recovers_after_restart(tmp_path):
    state_path = tmp_path / "publisher.json"
    version_conflict = "adjustment version or context conflict"
    attempts = []

    def assert_receipt_saved(payload):
        saved = json.loads(state_path.read_text())["published"][command_key(payload)]
        assert saved["request_id"] == payload["request_id"]
        assert saved["accepted_version"] == payload["version"]
        assert saved["applied_version"] == payload["version"] - 1

    def fail_second_post(payload):
        attempts.append(payload)
        if len(attempts) == 2:
            assert_receipt_saved(attempts[0])
            raise HttpError(409, version_conflict)

    page = target_page(target_row(objectives=["flag-1"]), target_row("a-2"))
    transport = ScopedTransport([page], before_post=fail_second_post)
    first_result = scoped_publisher(tmp_path, transport).publish_once()

    assert len(attempts) == 3
    first, failed, last = attempts
    completed = {command_key(first), command_key(last)}
    assert submitted_keys(first_result) == completed
    assert len(first_result["errors"]) == 1
    assert version_conflict in str(first_result["errors"][0])
    assert transport.events.count(("GET", "")) == 1
    assert set(json.loads(state_path.read_text())["published"]) == completed
    assert_receipt_saved(last)

    replay = ScopedTransport([page], ledger=transport.ledger)
    recovered = scoped_publisher(tmp_path, replay).publish_once()

    assert recovered["errors"] == []
    assert recovered["ledger_version"] == first_result["ledger_version"]
    assert submitted_keys(recovered) == {command_key(failed)}
    assert set(recovered["unchanged"]) == completed
    assert replay.events == [("GET", ""), ("POST", command_key(failed))]
    assert replay.posts == [failed]
    assert_receipt_saved(failed)


def test_l5_honeypot_and_behavior_replay_through_publisher(tmp_path):
    from scripts.blue_team.penalty_contract import PenaltyStore
    from scripts.blue_team.penalty_worker import run_once

    business = tmp_path / "business.jsonl"
    telemetry = tmp_path / "telemetry.jsonl"
    quarantine = tmp_path / "unattributed.jsonl"
    timestamp = "2026-11-15T00:00:01Z"
    business_records = [
        {"time": timestamp, "alert_type": "honeypot", "event_id": "mapped", "checkpoint_id": "demo-decoy"},
        {"time": timestamp, "alert_type": "honeypot", "event_id": "unmapped"},
        {"time": timestamp, "alert_type": "scan", "event_id": "below-threshold", "checkpoint_id": "demo-portal"},
    ]
    # The detector groups repeated hits by rule, container and window. Use four
    # distinct groups to reach the first behavior threshold (4 high × 3).
    telemetry_records = [
        {"time": timestamp, "process_exec": {"process": {
            "binary": "/bin/cat", "arguments": "/etc/shadow",
            "docker": f"synthetic-container-{index}", "exec_id": f"synthetic-{index}",
        }}}
        for index in range(4)
    ]
    for path, records in ((business, business_records), (telemetry, telemetry_records)):
        path.write_text("".join(json.dumps(row) + "\n" for row in records))
    store = PenaltyStore(tmp_path / "ledger.json")
    options = dict(business_logs=[business], telemetry_events=[telemetry],
                   checkpoint_scores={"demo-decoy": 300, "demo-portal": 100}, competition_base_score=1400,
                   unattributed_output=quarantine)
    run_once(store, "campaign", "team", **options)
    ledger = store.export()
    assert set(ledger["checkpoints"]) == {"demo-decoy", "demo-portal"}
    assert "unmapped" in quarantine.read_text()
    assert ledger["checkpoints"]["demo-decoy"]["penalty_ratio"] == 0.10
    assert ledger["checkpoints"]["demo-portal"]["penalty_ratio"] == 0
    assert ledger["competition"]["penalty_ratio"] == 0.05

    page = target_page(target_row(objectives=["portal-flag", "office-flag", "prod-flag", "core-flag"]))
    transport = ScopedTransport([page], ledger=ledger)
    mapping = {
        ("checkpoint", "demo-decoy"): TargetBinding(
            "demo-decoy", "checkpoint", "a-1", "old-revision", 2, "office-flag",
        ),
        ("checkpoint", "demo-portal"): TargetBinding(
            "demo-portal", "checkpoint", "a-1", "old-revision", 2, "portal-flag",
        ),
    }
    first = scoped_publisher(tmp_path, transport, target_map=mapping).publish_once()
    assert first["errors"] == []
    expected_targets = {"checkpoint:demo-decoy", "checkpoint:demo-portal", "competition:a-1"}
    assert submitted_keys(first) == expected_targets
    assert len(transport.posts) == len(expected_targets)
    assert {payload.get("objective_key"): payload["deduction_basis_points"]
            for payload in transport.posts} == {"office-flag": 1450, "portal-flag": 500, None: 500}

    run_once(store, "campaign", "team", **options)
    replay = ScopedTransport([page], ledger=store.export())
    second = scoped_publisher(tmp_path, replay, target_map=mapping).publish_once()
    assert second["ledger_version"] == first["ledger_version"] == ledger["version"]
    assert second["errors"] == []
    assert second["submitted"] == []
    assert set(second["unchanged"]) == expected_targets
    assert replay.posts == []


def test_publisher_reasons_stay_stable_within_a_penalty_tier(tmp_path):
    ledger = new_ledger("campaign", "team")
    transport = FakeTransport(ledger)
    publisher = BScorePublisher(
        FileOrHttpLedger(url="http://ledger", transport=transport),
        "http://sysfield", "secret", bindings(), tmp_path / "publisher.json", transport=transport,
    )

    for index in range(8):
        event = alert(index, category="behavior", source="telemetry")
        event["severity"] = "critical"
        ledger, _ = apply_window(ledger, alerts=[event], window_id=event["window_id"], scope="competition")
        if index == 3:
            transport.ledger = ledger
            first = publisher.publish_once()

    transport.ledger = ledger
    assert ledger["competition"]["reasons"]["competition.behavior.threshold_10"]["effective_count"] == 40
    assert ledger["version"] == first["ledger_version"]
    assert publisher.publish_once()["submitted"] == []
    assert len(transport.posts) == 1
    assert transport.posts[0]["reason"] == "competition.behavior.threshold_10"

    for index in (8, 9):
        event = alert(index, category="behavior", source="telemetry")
        event["severity"] = "critical"
        ledger, _ = apply_window(ledger, alerts=[event], window_id=event["window_id"], scope="competition")
    transport.ledger = ledger
    assert publisher.publish_once()["ledger_version"] == first["ledger_version"] + 1
    assert transport.posts[-1]["reason"] == "competition.behavior.threshold_50"
    assert transport.posts[-1]["deduction_basis_points"] == 1500


def test_rate_limit_pauses_submission_and_resumes_pending_targets(tmp_path, monkeypatch):
    clock = [100.0]
    monkeypatch.setattr("scripts.blue_team.platform_publisher.time.monotonic", lambda: clock[0])
    attempts = []

    def rate_limit_second_post(payload):
        attempts.append(command_key(payload))
        if len(attempts) == 2:
            raise HttpError(429, "adjustment rate exceeded", retry_after="12")

    page = target_page(target_row(objectives=["flag-1"]), target_row("a-2"))
    transport = ScopedTransport([page, page], before_post=rate_limit_second_post)
    publisher = scoped_publisher(tmp_path, transport)
    first = publisher.publish_once()
    assert len(first["submitted"]) == 1
    assert "HTTP 429" in first["errors"][0]
    assert len(attempts) == 2

    clock[0] += 11
    assert publisher.publish_once()["errors"]
    assert len(attempts) == 2

    clock[0] += 1
    resumed = publisher.publish_once()
    assert resumed["errors"] == []
    assert len(resumed["submitted"]) == 2
    assert attempts.count(attempts[0]) == 1


@pytest.mark.parametrize("status,headers", [(409, {}), (429, {"Retry-After": "12"})])
def test_http_transport_preserves_status_for_non_json_error(monkeypatch, status, headers):
    body = "<html>upstream error</html>"

    def http_failure(req, *, timeout):
        raise error.HTTPError(req.full_url, status, "Error", headers, io.BytesIO(body.encode()))

    monkeypatch.setattr(request, "urlopen", http_failure)
    with pytest.raises(HttpError) as caught:
        HttpTransport().post_json("http://sysfield/v1/scoring-adjustments", "secret", {})

    assert caught.value.status == status
    assert caught.value.retry_after == headers.get("Retry-After", "")
    assert body in str(caught.value)
