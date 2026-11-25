"""Read-only checks of a worker host, shared by `worker preflight` and the first step of `worker up`.

Nothing here writes or starts anything. Each check reports ok, warn or fail with what to do about it; only fail stops
`worker up`."""
from __future__ import annotations

import shutil
import subprocess
from dataclasses import dataclass
from typing import Callable

OK, WARN, FAIL = 'ok', 'warn', 'fail'


@dataclass(frozen=True)
class Check:
    name: str
    status: str
    detail: str


Run = Callable[[list[str]], subprocess.CompletedProcess]


def _run(command: list[str]) -> subprocess.CompletedProcess:
    return subprocess.run(command, capture_output=True, text=True, timeout=60)


def docker_available(run: Run) -> list[Check]:
    try:
        engine = run(['docker', 'version', '--format', '{{.Server.Version}}'])
    except (OSError, subprocess.SubprocessError):
        return [Check('docker', FAIL, 'docker is not installed or not on PATH')]
    if engine.returncode != 0:
        return [Check('docker', FAIL, 'the Docker daemon does not answer: ' + (engine.stderr.strip() or 'no output')[:160])]
    checks = [Check('docker', OK, f'engine {engine.stdout.strip()}')]
    plugin = run(['docker', 'compose', 'version', '--short'])
    checks.append(Check('docker compose', OK, f'plugin {plugin.stdout.strip()}') if plugin.returncode == 0 else
                  Check('docker compose', FAIL, 'the Compose plugin is missing: install docker-compose-plugin'))
    return checks


def python_dependencies() -> list[Check]:
    try:
        import yaml  # noqa: F401
    except ImportError:
        return [Check('python yaml', FAIL, 'PyYAML is missing: install python3-yaml')]
    return [Check('python yaml', OK, 'PyYAML is installed')]


def time_sync(run: Run) -> list[Check]:
    """A skewed clock breaks token expiry and makes archives hard to compare across hosts."""
    if shutil.which('timedatectl') is None:
        return [Check('time sync', WARN, 'timedatectl is not available; make sure the clock is synchronized')]
    answer = run(['timedatectl', 'show', '-p', 'NTPSynchronized', '--value'])
    if answer.returncode == 0 and answer.stdout.strip() == 'yes':
        return [Check('time sync', OK, 'the clock is synchronized')]
    return [Check('time sync', WARN, 'the clock is not reported as synchronized (enable chrony or systemd-timesyncd)')]


def missing_images(run: Run, names: list[str]) -> list[str]:
    return [name for name in names if run(['docker', 'image', 'inspect', name]).returncode != 0]


def images(run: Run, names: list[str], *, pull: bool) -> list[Check]:
    """Every image the stack will start must be on this host before anything is written, so a missing one does not
    surface halfway through the start. With pulling allowed a missing image is only a warning: `worker up` pulls it."""
    missing = missing_images(run, names)
    if not missing:
        return [Check('images', OK, f'all {len(names)} images are present')]
    detail = f'{len(missing)} of {len(names)} missing: ' + ', '.join(missing)
    if pull:
        return [Check('images', WARN, detail + ' (`worker up` will pull them)')]
    return [Check('images', FAIL, detail + ' (docker load them, or run without --no-pull)')]


def pull_missing(run: Run, names: list[str], *, pull: bool, out=print, attempts: int = 3) -> None:
    """Pull what is missing, retrying: registries and mirrors fail transiently. Images that exist only locally (a
    tag built on this host) cannot be pulled; that is reported with the way out."""
    missing = missing_images(run, names)
    if missing and not pull:
        raise ValueError('missing images and --no-pull was given: ' + ', '.join(missing))
    for name in missing:
        for attempt in range(1, attempts + 1):
            out(f'pulling {name} ({attempt}/{attempts})')
            if run(['docker', 'pull', name]).returncode == 0:
                break
        else:
            raise ValueError(f'cannot pull {name}: if it only exists on another machine, `docker save` it there and '
                             f'`docker load` it here')


def release_matches_env(env: dict[str, str], release: dict) -> list[Check]:
    """worker.env was written from an older bundle: warn instead of guessing which of the two is right."""
    if not release:
        return [Check('release', WARN, 'no release.json: this host was not set up from `worker bundle`')]
    expected = {'SYSFIELD_IMAGE': release.get('images', {}).get('backend'), 'SYSBOX_IMAGE': release.get('images', {}).get('sysbox')}
    stale = [f'{key} is {env.get(key)} but release.json says {want}' for key, want in expected.items()
             if want and env.get(key) and env.get(key) != want]
    label = release.get('release', 'unknown')
    if stale:
        return [Check('release', WARN, f'worker.env differs from release {label}: ' + '; '.join(stale))]
    return [Check('release', OK, f'matches release {label}')]


def compose_images(compose_run) -> list[str]:
    """The images of the services selected by this instance's profiles, as Compose resolves them."""
    done = compose_run('config', '--images')
    return sorted({line.strip() for line in done.stdout.splitlines() if line.strip()})



def observation_volume(run: Run, env: dict[str, str], *, read=None) -> list[Check]:
    """Observation writes under `<data dir>/campaigns` and only onto the host's observation volume.

    The capture gate checks the mount and the volume marker before writing anything; when the disk is mounted
    somewhere else it writes nothing and logs nothing, so the worker looks healthy while its evidence is lost. Check
    the same two facts here, where a failure can still stop the start."""
    volume = (env.get('SYSFIELD_OBS_VOLUME_ID') or '').strip()
    if not volume:
        return []
    data = (env.get('SYSFIELD_DATA_DIR') or '').rstrip('/')
    if not data:
        return [Check('observation volume', FAIL, 'SYSFIELD_DATA_DIR is not set')]
    target = f'{data}/campaigns'
    mount = run(['findmnt', '-n', '-o', 'TARGET', '--target', target])
    point = (mount.stdout or '').strip().splitlines()[0].strip() if (mount.stdout or '').strip() else ''
    if mount.returncode != 0 or point != target:
        return [Check('observation volume', FAIL,
                      f'{target} is not a mount point (it is on {point or "the root filesystem"}); mount this host\'s '
                      'observation disk there — otherwise capture writes nothing, silently')]
    try:
        marker = ((read or _read_text)(f'{target}/.sysfield-observation-volume')).strip()
    except OSError:
        return [Check('observation volume', FAIL,
                      f'{target} has no .sysfield-observation-volume marker; write this host\'s volume id into it')]
    if marker != volume:
        return [Check('observation volume', FAIL,
                      f'{target} belongs to another host\'s archive (volume {marker[:12]}…, not {volume[:12]}…); '
                      'refusing to capture into it')]
    return [Check('observation volume', OK, f'{target} is the observation volume')]


def _read_text(path: str) -> str:
    import pathlib
    return pathlib.Path(path).read_text(encoding='utf-8')

def run_checks(*, compose_run, env: dict[str, str], release: dict, pull: bool = True, run: Run = _run) -> list[Check]:
    checks = docker_available(run)
    checks += python_dependencies() + time_sync(run)
    if all(c.status != FAIL for c in checks):
        checks += images(run, compose_images(compose_run), pull=pull)
    checks += release_matches_env(env, release)
    checks += observation_volume(run, env)
    return checks


def render(checks: list[Check]) -> str:
    mark = {OK: ' ok ', WARN: 'warn', FAIL: 'FAIL'}
    return '\n'.join(f'[{mark[c.status]}] {c.name}: {c.detail}' for c in checks)


def failed(checks: list[Check]) -> bool:
    return any(c.status == FAIL for c in checks)
