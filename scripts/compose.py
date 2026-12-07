"""The shared Compose invocation boundary for Make, CLI and E2E."""
from __future__ import annotations
import argparse
import json
import os
from pathlib import Path
import subprocess
from typing import Sequence
from instance import ROOT, InstanceContext, resolve_instance

BASE_COMPOSE = ROOT / 'deploy/compose.yaml'
WORKER_COMPOSE = ROOT / 'deploy/worker/compose.yaml'


def stack_files(instance: InstanceContext) -> tuple[Path, ...]:
    return (WORKER_COMPOSE,) if instance.role == 'worker' else (BASE_COMPOSE,)


def compose_argv(instance: InstanceContext, *, compose_files: tuple[Path, ...] | None = None,
                 args: Sequence[str]) -> list[str]:
    command = ['docker', 'compose', '--project-name', instance.project, '--env-file', str(instance.env_file)]
    for profile in instance.profiles:
        command += ['--profile', profile]
    for path in compose_files or stack_files(instance):
        command += ['-f', str(path)]
    return command + list(args)


def run(instance: InstanceContext, *args: str, capture_output: bool = False,
        check: bool = True, base_env=None, compose_files=None, input: str | None = None):
    return subprocess.run(compose_argv(instance, compose_files=compose_files, args=args),
                          cwd=ROOT, env=instance.environment(base_env), check=check,
                          text=True, capture_output=capture_output, input=input)


def preflight(instance: InstanceContext, *, services: tuple[str, ...] = ()) -> None:
    """Read-only checks. Never tears down another project's host resources."""
    legacy = ROOT / 'deploy/sysbox/.sysbox/api'
    target = instance.data_root / 'sysbox'
    if legacy.exists() and legacy.resolve() != target.resolve():
        marker = instance.data_root / 'migration.json'
        try:
            record = json.loads(marker.read_text())
        except (OSError, ValueError):
            record = {}
        if not target.is_dir() or record.get('source') != str(legacy.resolve()) or record.get('destination') != str(target.resolve()) or record.get('status') != 'copied':
            raise ValueError('legacy Sysbox state needs a verified migration; run state preflight')
    if 'access' not in instance.profiles and 'access' not in services and 'sysbox-agent' not in services:
        return
    # The data plane refuses to reuse an interface another instance owns. Checking
    # the configured name (not a hardcoded cfwg0) is what lets a second instance
    # on the same host pick a free one instead of failing after the stack is up.
    tun = instance.settings.get('SYSFIELD_WG_TUN_NAME') or 'cfwg0'
    if Path(f'/sys/class/net/{tun}').exists():
        result = run(instance, 'ps', '--status', 'running', '-q', 'access', capture_output=True)
        if not result.stdout.strip():
            raise ValueError(f'{tun} belongs to an existing data plane; use a dedicated host or set SYSFIELD_WG_TUN_NAME to a free interface name')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project')
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--profiles', nargs='*', default=None)
    parser.add_argument('args', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    try:
        ctx = resolve_instance(project=args.project, env_file=args.env_file, caller_cwd=Path.cwd(),
                               environ=os.environ, profiles=None if args.profiles is None else tuple(args.profiles))
        command = args.args[1:] if args.args[:1] == ['--'] else args.args
        if not command:
            parser.error('a Compose command is required after --')
        if command[0] in ('up', 'start', 'restart', 'run'):
            preflight(ctx, services=tuple(command[1:]))
        run(ctx, *command)
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
