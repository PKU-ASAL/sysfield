"""Layout guard: every real suite is grouped and independent.

Cases express what environment they need (``single_host``, ``multihost``,
``private``, ``external``) and must not import each other. Shared fixtures and
helpers live in ``tests/e2e/support/``; a case importing another case makes the
directory tree lie about its dependencies.
"""
from __future__ import annotations

import builtins
import symtable
from pathlib import Path

E2E = Path(__file__).resolve().parents[1]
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
