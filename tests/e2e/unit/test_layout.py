"""Layout guard: every real suite is grouped and independent.

Cases express what environment they need (``single_host``, ``multihost``,
``private``, ``external``) and must not import each other. Shared fixtures and
helpers live in ``tests/e2e/support/``; a case importing another case makes the
directory tree lie about its dependencies.
"""
from __future__ import annotations

from pathlib import Path

CASES = Path(__file__).resolve().parents[1] / "cases"
GROUPS = {"single_host", "multihost", "private", "external"}


def test_cases_are_grouped_and_do_not_import_each_other() -> None:
    files = sorted(CASES.glob("*/test_*.py"))
    assert files, "no case modules found"
    for path in files:
        assert path.parent.name in GROUPS, f"{path} is outside a known environment group"
        assert (path.parent / "__init__.py").is_file(), f"{path.parent} is not a package"
        text = path.read_text()
        for other in files:
            module = f"tests.e2e.cases.{other.parent.name}.{other.stem}"
            assert module not in text, f"{path} imports {module}; move it to support/"
