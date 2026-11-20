from pathlib import Path

import yaml


SCENARIOS = Path(__file__).resolve().parents[2] / "campaigns" / "scenarios"


def test_every_current_scenario_declares_explicit_visibility_policy() -> None:
    files = sorted([*SCENARIOS.glob("prod/*/metadata.yaml"), *SCENARIOS.glob("test/*/metadata.yaml")])
    assert files
    for path in files:
        metadata = yaml.safe_load(path.read_text(encoding="utf-8"))
        assert metadata["contestant_view"] in {"full", "entry-only"}, path
        assert metadata["contestant_observation"] in {"assignment", "admin-only"}, path
        if metadata["contestant_view"] == "entry-only":
            entries = [x.strip() for x in metadata.get("contestant_entry_nodes", "").split(",") if x.strip()]
            assert entries, path
