from tests.e2e.support.detection import restart_problems

T0, T1 = "2026-11-23T10:00:00+00:00", "2026-11-23T10:05:00+00:00"
A, B = ("assign-a", 0), ("assign-b", 1)


def source(updated=T0, error=None, state="active"):
    return {"updated_at": updated, "error": error, "state": state}


def test_a_source_consumed_again_with_no_lost_alerts_is_fine():
    before = {A: source(), B: source()}
    after = {A: source(T1), B: source(T1, error="catching_up")}
    assert restart_problems(before, {A: {"x": 2}}, after, {A: {"x": 3, "y": 1}}) == []


def test_a_source_stuck_in_an_error_is_reported_whatever_the_error():
    for error in ("rejected", "unavailable", "not_found"):
        problems = restart_problems({A: source()}, {}, {A: source(T1, error=error)}, {})
        assert problems == [f"assign-a/0: error {error}"]


def test_a_source_that_was_not_consumed_again_is_reported_but_a_sealed_one_is_not():
    assert restart_problems({A: source()}, {}, {A: source(T0)}, {}) == ["assign-a/0: not consumed again"]
    assert restart_problems({A: source(state="sealed")}, {}, {A: source(T0, state="sealed")}, {}) == []
    assert restart_problems({A: source(state="sealed")}, {}, {A: source(T0, error="rejected", state="sealed")}, {}) == [
        "assign-a/0: error rejected"]


def test_a_missing_source_is_reported():
    assert restart_problems({A: source()}, {}, {}, {}) == ["assign-a/0: source disappeared"]


def test_lost_and_shrunk_alerts_are_reported_but_new_and_larger_ones_are_not():
    before = {A: {"x": 3, "y": 1, "z": 2}}
    problems = restart_problems({}, before, {}, {A: {"x": 2, "z": 5, "new": 1}})
    assert problems == ["assign-a/0: 1 alert(s) lost", "assign-a/0: 1 alert count(s) decreased"]
    assert restart_problems({}, before, {}, {A: {"x": 3, "y": 1, "z": 2}}) == []
