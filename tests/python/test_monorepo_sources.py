"""Moving source directories must not silently empty the sensor's canonical packages."""
import importlib.util
from pathlib import Path
import pytest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("tetragon_prepare", ROOT / "integrations/tetragon/prepare.py")
prepare = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prepare)

@pytest.mark.parametrize("package", ["observationarchive", "observationsource"])
def test_canonical_sources_resolve_after_module_move(package):
    files = prepare.canonical_sources(ROOT, package)
    assert files
    assert all(file.is_file() and not file.name.endswith("_test.go") for file in files)
    assert all(file.is_relative_to(ROOT / "services/match") for file in files)

def test_missing_canonical_sources_fail_closed(tmp_path):
    with pytest.raises(ValueError, match="canonical source package missing"):
        prepare.canonical_sources(tmp_path, "observationarchive")
