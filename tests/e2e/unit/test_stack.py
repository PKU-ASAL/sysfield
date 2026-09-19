from __future__ import annotations

from pathlib import Path

from tests.e2e.harness.stack import Stack


def test_stack_allocates_unique_projects_and_ports(tmp_path: Path) -> None:
    first = Stack.create(tmp_path / "one")
    second = Stack.create(tmp_path / "two")
    assert first.project != second.project
    assert set(first.ports.values()).isdisjoint(second.ports.values())
    assert all(port > 0 for port in first.ports.values())


def test_stack_environment_uses_test_owned_paths(tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    environment = stack.environment()
    assert environment["COMPOSE_PROJECT_NAME"] == stack.project
    assert environment["E2E_ARTIFACT_DIR"] == str((tmp_path / "run").resolve())
    assert environment["CYBERFIELD_MASTER_KEY"]
    assert environment["OAUTH_SUPER_ADMIN_STUDENT_ID"] == "e2e-admin"
