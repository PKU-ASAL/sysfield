from pathlib import Path

import pytest
import yaml

from tests.e2e.cases.single_host.test_release_lifecycle import assignment_ready, write_scenarios
from tests.e2e.harness.campaign import read_scenario_bundle


def test_lifecycle_fixture_has_no_challenge_or_secret_dependency(tmp_path: Path):
    names = write_scenarios(tmp_path)
    assert len(names) == 3 and len(set(names)) == 3
    # Publication identifies scenarios by the full bundle (including metadata),
    # independently of the shared Sysbox subtree's content-addressed revision.
    bundles = [read_scenario_bundle(tmp_path / name) for name in names]
    assert len({tuple(sorted(bundle.items())) for bundle in bundles}) == 3
    for name in names:
        directory = tmp_path / name
        metadata = yaml.safe_load((directory / "metadata.yaml").read_text())
        assert metadata["contestant_view"] == "full"
        assert metadata["contestant_observation"] == "admin-only"
        assert yaml.safe_load((directory / "canary.yaml").read_text())["canary"]["flags"] == []
        topology = (directory / "sysbox/field.sysbox.hcl").read_text()
        assert 'source       = "alpine:3.20"' in topology
        assert "secret://" not in topology
        assert 'argv = ["/bin/true"]' in topology


def test_ready_wait_rejects_old_generation_and_stale_ready_outcome():
    ready = {"assignment_id": "a", "active": True, "phase": "ready", "outcome": "ready", "generation": 1}
    assert assignment_ready(ready, generation=1) == ready
    assert assignment_ready(ready, generation=2) is None
    assert assignment_ready({**ready, "phase": "gone"}, generation=1) is None
    assert assignment_ready({**ready, "active": False}, generation=1) is None
    assert assignment_ready({**ready, "suspend_pending": True}, generation=1) is None


def test_ready_wait_reports_failure_instead_of_waiting_until_timeout():
    with pytest.raises(AssertionError, match="assignment a failed"):
        assignment_ready({"assignment_id": "a", "outcome": "failed"})
