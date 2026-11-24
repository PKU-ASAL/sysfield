"""docs/reference/cli.md lists every ./sysfield subcommand, so a new command cannot ship undocumented."""
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PAGE = (ROOT / "docs/reference/cli.md").read_text(encoding="utf-8")


def subcommands(*args):
    out = subprocess.check_output([str(ROOT / "sysfield"), *args, "--help"], text=True, cwd=ROOT)
    block = out.split("positional arguments:")[1].split("options:")[0]
    return re.findall(r"^    (\w[\w-]*)\s{2,}", block, re.M)


def test_every_command_is_documented():
    for name in subcommands():
        assert f"`./sysfield {name}`" in PAGE or f"## {name}" in PAGE, name
    for group in ("worker", "detector"):
        for name in subcommands(group):
            assert f"`./sysfield {group} {name}`" in PAGE, (group, name)
