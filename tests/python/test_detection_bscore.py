import importlib.util

import pytest


def calculate(alerts, awards):
    assert importlib.util.find_spec("scripts.blue_team.detection_bscore") is not None, "detection scoring bridge missing"
    from scripts.blue_team.detection_bscore import calculate_target
    return calculate_target(alerts, awards)


def alert(index):
    return dict(id=str(index), source="telemetry", category="behavior", severity="high",
                window_id=f"rule:{index * 30}", window_seconds=30, dedup_key=f"rule:{index}")


def test_actual_awards_are_rounded_individually():
    result = calculate([alert(index) for index in range(4)], [{"base_score": 10}, {"base_score": 10}])
    assert result["basis_points"] == 500
    assert result["net_score"] == 20


def test_alerts_without_awards_retain_penalty():
    result = calculate([alert(index) for index in range(4)], [])
    assert result["basis_points"] == 500
    assert result["net_score"] == 0


def test_missing_scope_cannot_be_treated_as_zero():
    assert importlib.util.find_spec("scripts.blue_team.detection_bscore") is not None
    from scripts.blue_team.detection_bscore import require_sources
    with pytest.raises(ValueError):
        require_sources([], "campaign", "a", [0], 120)


def test_failed_business_source_blocks_publication():
    from datetime import datetime, timezone
    from scripts.blue_team.detection_bscore import require_sources
    source = dict(campaign_id="campaign", assignment_id="a", generation=0,
                  source="observation", updated_at=datetime.now(timezone.utc).isoformat(), error=None)
    with pytest.raises(ValueError):
        require_sources([source, {**source, "source": "business:access.jsonl", "error": "missing"}],
                        "campaign", "a", [0], 120)


def _source(**changes):
    from datetime import datetime, timedelta, timezone
    row = dict(campaign_id="campaign", assignment_id="a", generation=0, source="observation",
               updated_at=(datetime.now(timezone.utc) - timedelta(hours=3)).isoformat(), error=None)
    return {**row, **changes}


def test_sealed_generation_is_not_stale_however_old_its_last_checkpoint():
    from scripts.blue_team.detection_bscore import require_sources
    require_sources([_source(state="sealed")], "campaign", "a", [0], 120)


def test_unsealed_generation_still_goes_stale():
    from scripts.blue_team.detection_bscore import require_sources
    for state in ("active", "draining", None):
        with pytest.raises(ValueError, match="stale"):
            require_sources([_source(state=state)], "campaign", "a", [0], 120)


def test_sealed_generation_with_error_or_no_checkpoint_still_blocks():
    from scripts.blue_team.detection_bscore import require_sources
    with pytest.raises(ValueError):
        require_sources([_source(state="sealed", error="protocol")], "campaign", "a", [0], 120)
    with pytest.raises(ValueError):
        require_sources([_source(state="sealed", updated_at=None)], "campaign", "a", [0], 120)


def test_pending_generation_with_runtime_evidence_blocks_scoring():
    """Runtime says the generation ran but detection has no data yet: not zero alerts."""
    from scripts.blue_team.detection_bscore import require_sources
    with pytest.raises(ValueError):
        require_sources([_source(state="pending", updated_at=None)], "campaign", "a", [0], 120)


def test_describe_error_names_the_kind_and_the_reason_on_one_bounded_line():
    from scripts.blue_team import detection_bscore as bscore
    assert bscore.describe_error(ValueError("stale detection source assign-1/G0")) == "ValueError: stale detection source assign-1/G0"
    assert bscore.describe_error(ValueError("a\nb  c")) == "ValueError: a b c"
    assert bscore.describe_error(ValueError()) == "ValueError"
    assert len(bscore.describe_error(ValueError("x" * 1000))) == len("ValueError: ") + 200
