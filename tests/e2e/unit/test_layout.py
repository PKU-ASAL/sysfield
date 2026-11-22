"""Layout guard: every real suite is grouped and independent.

Cases express what environment they need (``single_host``, ``multihost``,
``private``, ``external``) and must not import each other. Shared fixtures and
helpers live in ``tests/e2e/support/``; a case importing another case makes the
directory tree lie about its dependencies.
"""
from __future__ import annotations

import builtins
import re
import symtable
from pathlib import Path

import yaml

from tests.e2e.harness.campaign import resolve_bundle

E2E = Path(__file__).resolve().parents[1]
ROOT = E2E.parents[1]
SCENARIOS = ROOT / "campaigns" / "scenarios"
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


def _unbound_globals(path: Path) -> set[str]:
    """Names a module reads as globals but never binds: a NameError at run time."""
    module = symtable.symtable(path.read_text(), str(path), "exec")
    tables, pending = [], [module]
    while pending:
        table = pending.pop()
        tables.append(table)
        pending.extend(table.get_children())
    bound = {symbol.get_name() for symbol in module.get_symbols()
             if symbol.is_assigned() or symbol.is_imported() or symbol.is_namespace()}
    bound |= {symbol.get_name() for table in tables for symbol in table.get_symbols()
              if symbol.is_declared_global() and symbol.is_assigned()}
    bound |= set(dir(builtins)) | {"__file__", "__name__", "__doc__", "__spec__", "__package__"}
    return {symbol.get_name() for table in tables for symbol in table.get_symbols()
            if symbol.is_global() and symbol.is_referenced()} - bound


def test_every_e2e_module_binds_the_globals_it_reads() -> None:
    # Real-stack suites are not imported by any unit run, so a constant or helper
    # lost while moving code only surfaces minutes into a real run.
    unbound = {}
    for path in sorted(E2E.rglob("*.py")):
        if "import *" in path.read_text():
            continue
        missing = _unbound_globals(path)
        if missing:
            unbound[str(path.relative_to(E2E))] = sorted(missing)
    assert not unbound, f"modules read globals they never bind: {unbound}"


def test_every_fixture_scenario_resolves_to_a_bundle() -> None:
    fixtures = sorted((E2E / "fixtures").glob("*.yaml"))
    assert fixtures, "no campaign fixtures found"
    for fixture in fixtures:
        for scenario in yaml.safe_load(fixture.read_text()).get("scenarios") or []:
            assert resolve_bundle(SCENARIOS, scenario).is_dir(), f"{fixture.name}: {scenario}"


_PATH_PARTS = re.compile(r'"scenarios"\s*/\s*"([^"]+)"(?:\s*/\s*"([^"]+)")?')
_PATH_TEXT = re.compile(r"campaigns/scenarios/([A-Za-z0-9._-]+)(?:/([A-Za-z0-9._-]+))?")


def test_scenario_paths_in_code_point_at_existing_bundles() -> None:
    # A bundle lives at campaigns/scenarios/<tier>/<name>; a path written before
    # the tiers existed still imports fine and only fails inside a real run.
    stale = []
    for base in ("tests/e2e", "scripts", "deploy"):
        for path in sorted((ROOT / base).rglob("*")):
            if path.suffix not in {".py", ".sh", ".yaml", ".yml"} or "__pycache__" in path.parts or path == Path(__file__):
                continue
            text = path.read_text(errors="replace")
            for tier, name in _PATH_PARTS.findall(text) + _PATH_TEXT.findall(text):
                if not (SCENARIOS / tier).is_dir() or (name and not (SCENARIOS / tier / name).exists()):
                    stale.append(f"{path.relative_to(ROOT)}: {tier}/{name}".rstrip("/"))
    assert not stale, f"scenario paths that do not exist: {sorted(set(stale))}"


_ROOT_JOIN = re.compile(r'\b(?:SCENARIO_ROOT|SCENARIOS_ROOT|scenario_root)\s*/\s*"([^"/]+)"')
_FIXTURE = re.compile(r'(?:parent|parents\[\d\])\s*/\s*"fixtures"\s*/\s*"([^"]+)"')


def test_cases_do_not_join_bare_bundle_names_or_missing_fixtures() -> None:
    # Bundles live under a tier: use resolve_bundle(), never root / "<name>".
    problems = []
    for path in sorted(E2E.rglob("*.py")):
        if "__pycache__" in path.parts or path == Path(__file__):
            continue
        text = path.read_text()
        for name in _ROOT_JOIN.findall(text):
            if name not in {"prod", "test", "archive"}:
                problems.append(f"{path.relative_to(ROOT)}: scenarios root / {name!r}")
        if _FIXTURE.search(text) and not all((E2E / "fixtures" / name).is_file() for name in _FIXTURE.findall(text)):
            problems.append(f"{path.relative_to(ROOT)}: fixture path does not exist")
        if 'parent/"fixtures"' in text.replace(" ", "") and "cases" in path.parts:
            problems.append(f"{path.relative_to(ROOT)}: fixtures resolved next to the case, not tests/e2e/fixtures")
    assert not problems, problems


def _make_targets() -> dict[str, str]:
    targets, current = {}, None
    for line in (ROOT / "Makefile").read_text().splitlines():
        match = re.match(r"^([A-Za-z0-9_.-]+):", line)
        if match:
            current = match.group(1)
            targets[current] = ""
        elif current and line.startswith("\t"):
            targets[current] += line + "\n"
    return targets


def test_documented_e2e_commands_exist_and_pass_required_workers() -> None:
    targets = _make_targets()
    documented = set(re.findall(r"make (e2e-[a-z0-9-]+)", (E2E / "README.md").read_text()))
    assert not documented - set(targets), f"documented but missing: {sorted(documented - set(targets))}"
    for target, recipe in targets.items():
        for case in re.findall(r"tests/e2e/cases/[a-z_]+/test_[a-z0-9_]+\.py", recipe):
            if "at least two workers" in (ROOT / case).read_text():
                assert "E2E_RECONCILE_WORKERS" in recipe, f"{target} runs {case} without E2E_RECONCILE_WORKERS"
