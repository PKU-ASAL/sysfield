"""Operator-facing docs name one entry point, ./sysfield; `make` and `python3 scripts/` are implementation details."""
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OPERATOR_DIRS = ('docs/get-started', 'docs/guides', 'docs/runbooks', 'docs/reference')
# Operations that ./sysfield already wraps (scripts/sysfield.py OPERATIONS) plus the Sysbox first start.
MAKE_OPERATIONS = ('up', 'deploy', 'down', 'status', 'logs', 'restart', 'health', 'config-check', 'backup-db', 'bootstrap')
# Scripts with a ./sysfield command. Forensic exporters and recovery tools are separate tools and may be named directly.
WRAPPED_SCRIPTS = ('worker_bundle', 'compose', 'upgrade_precheck', 'scenario_images', 'import_scenarios', 'scenario',
                   'campaign', 'doctor', 'detector', 'state_migration', 'migrate_config')
PATTERNS = (re.compile(r'python3 (?:\./)?scripts/(?:' + '|'.join(WRAPPED_SCRIPTS) + r')\.py'),
            re.compile(r'(?<![\w-])make (?:' + '|'.join(MAKE_OPERATIONS) + r')(?![\w-])'))


def offenders():
    found = []
    for directory in OPERATOR_DIRS:
        for page in sorted((ROOT / directory).rglob('*.md')):
            for number, line in enumerate(page.read_text(encoding='utf-8').splitlines(), 1):
                if any(pattern.search(line) for pattern in PATTERNS):
                    found.append(f'{page.relative_to(ROOT)}:{number}: {line.strip()[:110]}')
    return found


def test_operator_docs_only_name_sysfield():
    assert offenders() == []
