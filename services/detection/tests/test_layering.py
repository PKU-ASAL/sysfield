"""The detection service keeps its layers apart: core is pure, adapters do the I/O, app orchestrates."""
import ast
from pathlib import Path

PACKAGE = Path(__file__).resolve().parents[1] / "src" / "detection"
# layer -> layers it may import from
ALLOWED = {"core": {"core"}, "app": {"core", "app"}, "adapter": {"core", "adapter"}}
DIRECTORY_SCANS = {"glob", "rglob", "walk", "scandir", "listdir"}


def layer_of(path: Path):
    parts = path.relative_to(PACKAGE).parts
    return parts[0] if parts[0] in ALLOWED else None


def imported_layers(path: Path, tree: ast.AST):
    package = list(path.relative_to(PACKAGE).parent.parts)
    found = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.ImportFrom) and node.level:
            base = package[: len(package) - (node.level - 1)] if node.level > 1 else package
            parts = base + (node.module.split(".") if node.module else [])
            if parts and parts[0] in ALLOWED:
                found.add(parts[0])
            elif not parts and node.names:
                found.update(alias.name for alias in node.names if alias.name in ALLOWED)
        elif isinstance(node, ast.ImportFrom) and node.module and node.module.split(".")[:1] == ["detection"]:
            parts = node.module.split(".")
            if len(parts) > 1 and parts[1] in ALLOWED:
                found.add(parts[1])
    return found


def directory_scans(tree: ast.AST):
    return sorted({node.func.attr for node in ast.walk(tree)
                   if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr in DIRECTORY_SCANS})


def sources():
    for path in sorted(PACKAGE.rglob("*.py")):
        layer = layer_of(path)
        if layer:
            yield path, layer, ast.parse(path.read_text())


def test_each_layer_imports_only_from_the_layers_it_may_use():
    for path, layer, tree in sources():
        extra = imported_layers(path, tree) - ALLOWED[layer]
        assert not extra, f"{path.relative_to(PACKAGE)} ({layer}) imports from {sorted(extra)}"


def test_core_never_walks_directories():
    """Finding collector files on disk is adapter work; core rules receive parsed events."""
    for path, layer, tree in sources():
        if layer == "core":
            assert not directory_scans(tree), f"{path.relative_to(PACKAGE)} scans directories: {directory_scans(tree)}"


def test_the_checks_have_teeth():
    layered = ast.parse("from ...adapter.collector.logs import analyze_logs\nfrom ..events import digest\n")
    assert imported_layers(PACKAGE / "core" / "rules" / "x.py", layered) == {"adapter", "core"}
    assert directory_scans(ast.parse("def f(p):\n    return p.rglob('*')\n")) == ["rglob"]
    assert directory_scans(ast.parse("def f(p):\n    return open(p)\n")) == []
