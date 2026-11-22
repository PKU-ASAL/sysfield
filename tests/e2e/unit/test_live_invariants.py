from tests.e2e.support.detection import LiveInvariants, expected_bps


class Clock:
    now = 0.0

    def __call__(self):
        return self.now


def alert(identifier, severity="high", count=1, key=None):
    return {"id": identifier, "source": "telemetry", "category": "behavior", "severity": severity,
            "occurrence_count": count, "dedup_key": key or identifier}


def target(bps=0, awards=(), status="current", accepted=1, applied=1):
    return {"assignment_id": "a1", "team_id": "t1", "applied_basis_points": bps, "status": status,
            "accepted_version": accepted, "applied_version": applied, "awards": list(awards)}


def board(*targets):
    net = sum(a["net_score"] for t in targets for a in t["awards"])
    return {"targets": list(targets), "standings": [{"team_id": "t1", "score": net}]}


def run(invariants, clock, seconds, sources, alerts, b_board, step=10):
    found = []
    for _ in range(0, seconds + 1, step):
        found += invariants.observe(sources, alerts, b_board)
        clock.now += step
    return found


def setup():
    clock = Clock()
    return LiveInvariants(clock=clock), clock


def test_a_moving_state_is_not_a_violation_until_it_persists():
    inv, clock = setup()
    sources = {("a1", 0): {"error": "gateway_unavailable", "state": "unknown"}}
    assert run(inv, clock, 20, sources, {}, None) == []
    assert run(inv, clock, 30, sources, {}, None)


def test_catching_up_and_pending_are_not_errors():
    inv, clock = setup()
    sources = {("a1", 0): {"error": "catching_up", "state": "active"}, ("a2", 0): {"error": None, "state": "pending"}}
    assert run(inv, clock, 120, sources, {}, None) == []


def test_a_recovered_source_resets_the_clock():
    inv, clock = setup()
    bad = {("a1", 0): {"error": "x", "state": "unknown"}}
    good = {("a1", 0): {"error": None, "state": "active"}}
    run(inv, clock, 20, bad, {}, None)
    run(inv, clock, 20, good, {}, None)
    assert run(inv, clock, 20, bad, {}, None) == []


def test_an_award_without_any_alert_fails_after_its_grace():
    inv, clock = setup()
    award = {"base_score": 100, "net_score": 100}
    assert run(inv, clock, 170, {}, {}, board(target(awards=[award]))) == []
    assert any("no_alert" in v for v in run(inv, clock, 30, {}, {}, board(target(awards=[award]))))


def test_first_alert_latency_is_measured_from_the_award():
    inv, clock = setup()
    award = {"base_score": 100, "net_score": 100}
    run(inv, clock, 30, {}, {}, board(target(awards=[award])))
    run(inv, clock, 0, {}, {("a1", 0): [alert("x")]}, board(target(awards=[award])))
    assert inv.latency == {"a1": 40.0}


def test_net_score_must_follow_the_applied_deduction():
    inv, clock = setup()
    wrong = target(bps=1000, awards=[{"base_score": 300, "net_score": 300}])
    assert any("b_board" in v for v in run(inv, clock, 40, {}, {("a1", 0): [alert("x")]}, board(wrong)))


def test_a_pending_projection_gets_longer_than_a_wrong_one():
    inv, clock = setup()
    pending = target(status="pending", accepted=2, applied=1)
    assert run(inv, clock, 170, {}, {}, board(pending)) == []
    assert any("b_pending" in v for v in run(inv, clock, 30, {}, {}, board(pending)))


def test_settled_alerts_must_be_scored_as_the_independent_recomputation():
    inv, clock = setup()
    alerts = {("a1", 0): [alert(str(i), "critical") for i in range(3)]}  # 15 weighted -> 500 bps
    assert expected_bps(alerts[("a1", 0)]) == 500
    award = {"base_score": 100, "net_score": 100}
    unscored = board(target(bps=0, awards=[award]))
    assert run(inv, clock, 100, {}, alerts, unscored) == []
    assert any("b_unscored" in v for v in run(inv, clock, 60, {}, alerts, unscored))


def test_alerts_still_changing_are_not_judged_against_the_score():
    inv, clock = setup()
    award = {"base_score": 100, "net_score": 100}
    for i in range(1, 20):
        alerts = {("a1", 0): [alert(str(n), "critical") for n in range(i)]}
        assert inv.observe({}, alerts, board(target(bps=0, awards=[award]))) == []
        clock.now += 10
