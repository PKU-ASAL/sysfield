"""`sysfield doctor`: read-only checks of an instance, reported all at once.

It never changes anything and never prints a secret. Every check returns a level:
  ok    nothing to do
  warn  works, but an operator should look
  fail  the instance will not start or will not work

Credential expiry lives only in the platform database (the token is opaque), so it is an estimate recorded
by `detector up`, and is labelled as one.
"""
from __future__ import annotations

import json
import os
import re
import shutil
import stat
import subprocess
from dataclasses import dataclass
from pathlib import Path
from urllib.request import urlopen

import worker_join
import worker_registry

ROOT = Path(__file__).resolve().parents[1]
REQUIRED = re.compile(r'\$\{([A-Z_][A-Z0-9_]*):\?')
WEAK = {'', 'change-me', 'changeme', 'password', 'admin', 'sysfield', 'secret'}
GIB = 1 << 30
LOW_FREE_GIB = 20
LOW_FREE_FRACTION = 0.10


@dataclass(frozen=True)
class Result:
    level: str  # ok | warn | fail
    name: str
    detail: str = ''

    def line(self) -> str:
        tag = {'ok': ' ok ', 'warn': 'warn', 'fail': 'FAIL'}[self.level]
        return f'[{tag}] {self.name}' + (f': {self.detail}' if self.detail else '')


def ok(name, detail=''): return Result('ok', name, detail)
def warn(name, detail=''): return Result('warn', name, detail)
def fail(name, detail=''): return Result('fail', name, detail)


def required_variables(compose_file: Path) -> list[str]:
    return sorted(set(REQUIRED.findall(compose_file.read_text(encoding='utf-8'))))


def check_env_file(path: Path, values: dict[str, str], required: list[str], environ: dict[str, str]) -> list[Result]:
    results = []
    mode = stat.S_IMODE(path.stat().st_mode)
    results.append(ok('environment file permissions', f'{path} is {oct(mode)}') if mode & 0o077 == 0 else
                   warn('environment file permissions', f'{path} is {oct(mode)}; it holds secrets, use 0600'))
    missing = [name for name in required if not (values.get(name) or environ.get(name))]
    results.append(ok('required settings', f'{len(required)} present') if not missing else
                   fail('required settings', 'missing: ' + ', '.join(missing)))
    value = lambda key: values.get(key) or environ.get(key) or ''  # noqa: E731
    weak = []
    if value('SYSFIELD_MASTER_KEY') and len(value('SYSFIELD_MASTER_KEY')) < 32:
        weak.append('SYSFIELD_MASTER_KEY is shorter than 32 characters')
    if value('SYSFIELD_WG_PRIVATE_KEY') and not re.fullmatch(r'[0-9a-fA-F]{64}', value('SYSFIELD_WG_PRIVATE_KEY')):
        weak.append('SYSFIELD_WG_PRIVATE_KEY is not 64 hexadecimal characters')
    if value('SYSFIELD_WG_CONTROL_TOKEN') and len(value('SYSFIELD_WG_CONTROL_TOKEN')) < 32:
        weak.append('SYSFIELD_WG_CONTROL_TOKEN is shorter than 32 characters')
    for key, default in (('SYSBOX_POSTGRES_PASSWORD', 'change-me'), ('SYSFIELD_POSTGRES_PASSWORD', 'sysfield'),
                         ('GRAFANA_ADMIN_PASSWORD', '')):
        if key in values and values[key].lower() in WEAK | {default}:
            weak.append(f'{key} is a default or trivial value')
    results.append(ok('secret strength') if not weak else fail('secret strength', '; '.join(weak)))
    return results


def check_disk(label: str, path: Path, usage=shutil.disk_usage) -> Result:
    if not path.exists():
        return warn(label, f'{path} does not exist yet')
    total, _used, free = usage(path)
    detail = f'{free / GIB:.0f} GiB free of {total / GIB:.0f} GiB at {path}'
    if free / GIB < LOW_FREE_GIB or free / total < LOW_FREE_FRACTION:
        return warn(label, detail + f' (below {LOW_FREE_GIB} GiB or {int(LOW_FREE_FRACTION * 100)}%)')
    return ok(label, detail)


def check_workers(registry: dict, probe=worker_registry.probe) -> list[Result]:
    if not registry['workers']:
        return [warn('workers', 'none registered: this is a single-host instance, or the registry is still hand-written in the environment file')]
    results = []
    for name in sorted(registry['workers']):
        entry = registry['workers'][name]
        problems = probe(entry, name)
        results.append(fail(f'worker {name}', '; '.join(problems)) if problems else ok(f'worker {name}', 'answers as itself'))
        extra = []
        if not entry.get('capacity'):
            extra.append('no capacity set (admission is left to the worker; see docs/guides/run-a-competition.md)')
        if entry.get('cordoned'):
            extra.append('cordoned: receives no new environments')
        if extra:
            results.append(warn(f'worker {name} placement', '; '.join(extra)))
    return results


def check_registry_source(text: str, registry_path: Path) -> list[Result]:
    hand = worker_registry.defined_outside_block(text)
    if hand and registry_path.exists():
        return [fail('worker registry', f'{", ".join(sorted(set(hand)))} is set by hand while {registry_path} also exists; '
                                       'two definitions of the same registry')]
    return []


def check_detector(directory: Path, *, get=None, report=None, credentials=None) -> list[Result]:
    name = f'detector {directory.name}'
    env_path = directory / 'detector.env'
    if not env_path.exists():
        return [fail(name, f'{env_path} is missing')]
    values = worker_join.parse_env(env_path.read_text(encoding='utf-8'))
    results = []
    wanted = ('detector-platform-token', 'scorer-platform-token', 'detector-api-token', 'detector-cursor-key')
    problems = []
    for secret in wanted:
        path = directory / 'secrets' / secret
        if not path.exists():
            problems.append(f'{secret} is missing')
        elif stat.S_IMODE(path.stat().st_mode) & 0o007:
            problems.append(f'{secret} is readable by everyone')
    results.append(fail(f'{name} secrets', '; '.join(problems)) if problems else ok(f'{name} secrets', 'all four present, not world-readable'))
    mode = values.get('BSCORE_MODE', 'preview')
    results.append(ok(f'{name} mode', mode) if mode in ('preview', 'publish') else fail(f'{name} mode', f'BSCORE_MODE={mode!r}'))
    port = values.get('DETECTOR_HOST_PORT')
    if get and port:
        try:
            get(f'http://127.0.0.1:{port}/healthz')
            results.append(ok(f'{name} health', f'answers on 127.0.0.1:{port}'))
        except OSError as error:
            results.append(fail(f'{name} health', f'not answering on 127.0.0.1:{port}: {type(error).__name__}'))
    if report is not None:
        data = report(directory)
        if data is None:
            results.append(warn(f'{name} scorer report', 'not readable (is the scorer running?)'))
        else:
            import detector
            summary = detector.summarize_report(data)
            interval = float(values.get('BSCORE_INTERVAL', '300'))
            blockers = detector.publish_blockers(summary, now=_now(), max_age_seconds=3 * interval + 60)
            results.append(ok(f'{name} scorer report', f'{summary["targets"]} targets, {summary["errors"]} errors') if not blockers else
                           warn(f'{name} scorer report', '; '.join(blockers)))
    results.extend(check_credentials(name, values, credentials(directory, values) if credentials else None))
    return results


EXPIRY_WARN_DAYS = 7


def check_credentials(name: str, values: dict[str, str], rows: list[dict] | None, now=None) -> list[Result]:
    """The platform's own listing is authoritative (it sees revocation, expiry and a disabled issuer). Without it
    (no administrator recorded, or the platform unreachable) fall back to the estimate recorded at issue time."""
    if rows is None:
        return check_expiry(name, values, now)
    from datetime import datetime
    now = now or _now()
    results = []
    for profile in ('detector', 'scorer'):
        mine = [r for r in rows if r.get('subject') == profile]
        usable = [r for r in mine if r.get('status') == 'active']
        label = f'{name} {profile} credential'
        if not usable:
            states = ', '.join(sorted({r.get('status', '?') for r in mine})) or 'none issued'
            results.append(fail(label, f'no active credential ({states}); run `sysfield detector up` after removing the old token file, or issue one on the service-credentials page'))
            continue
        best = max(datetime.fromisoformat(r['expires_at'].replace('Z', '+00:00')) for r in usable)
        left = (best - now).total_seconds() / 86400
        text = f'{left:.1f} days left (platform value)'
        results.append(warn(label, text + '; issue a new one first, then revoke the old') if left <= EXPIRY_WARN_DAYS else ok(label, text))
    return results


def check_expiry(name: str, values: dict[str, str], now=None) -> list[Result]:
    """Expiry as recorded by `detector up` (issue time plus --days). The token is opaque and the platform's
    database holds the real value, so this is an estimate and says so."""
    from datetime import datetime
    now = now or _now()
    found = {k.removeprefix('CREDENTIAL_EXPIRES_AT_').lower(): v for k, v in values.items() if k.startswith('CREDENTIAL_EXPIRES_AT_')}
    if not found:
        return [warn(f'{name} credential expiry', 'not recorded (set up before expiry tracking): check the service-credentials page')]
    results = []
    for profile, text in sorted(found.items()):
        try:
            left = (datetime.fromisoformat(text) - now).total_seconds() / 86400
        except ValueError:
            results.append(warn(f'{name} {profile} credential expiry', 'unreadable recorded value'))
            continue
        note = 'recorded estimate, not read from the platform'
        if left <= 0:
            results.append(fail(f'{name} {profile} credential expiry', f'expired {-left:.1f} days ago ({note})'))
        elif left <= EXPIRY_WARN_DAYS:
            results.append(warn(f'{name} {profile} credential expiry', f'{left:.1f} days left ({note}); issue a new one before then'))
        else:
            results.append(ok(f'{name} {profile} credential expiry', f'{left:.0f} days left ({note})'))
    return results


def _now():
    from datetime import datetime, timezone
    return datetime.now(timezone.utc)


def check_api(base_url: str, get) -> list[Result]:
    results = []
    for path in ('/health', '/ready'):
        try:
            get(base_url.rstrip('/') + path)
            results.append(ok(f'api {path}', base_url))
        except OSError as error:
            results.append(fail(f'api {path}', f'{base_url}: {type(error).__name__}'))
    return results


def check_containers(run) -> list[Result]:
    try:
        out = run()
    except (OSError, subprocess.CalledProcessError) as error:
        return [warn('containers', f'could not list them: {type(error).__name__}')]
    rows = []
    try:
        parsed = json.loads(out)
        rows = parsed if isinstance(parsed, list) else [parsed]
    except ValueError:
        for line in out.splitlines():
            try:
                rows.append(json.loads(line))
            except ValueError:
                continue
    bad = []
    count = len(rows)
    for row in rows:
        state, health = row.get('State', ''), row.get('Health', '')
        if state not in ('running',) or health == 'unhealthy':
            bad.append(f"{row.get('Service', row.get('Name', '?'))} is {state}{'/' + health if health else ''}")
    if not count:
        return [warn('containers', 'none found for this project')]
    return [fail('containers', '; '.join(bad)) if bad else ok('containers', f'{count} running')]


def summarize(results: list[Result]) -> tuple[int, int, int]:
    return (sum(r.level == 'ok' for r in results), sum(r.level == 'warn' for r in results), sum(r.level == 'fail' for r in results))


def run(ctx, *, out=print, get=None, container_lines=None, docker_root=None, probe=worker_registry.probe,
        report=None, credentials=None, usage=shutil.disk_usage, environ=None) -> int:
    """Run every applicable check against one instance. Returns 0 (no failures) or 2."""
    get = get or (lambda url: urlopen(url, timeout=5).close())
    environ = dict(os.environ if environ is None else environ)
    text = ctx.env_file.read_text(encoding='utf-8')
    values = worker_join.parse_env(text)
    compose = ROOT / ('deploy/worker/compose.yaml' if ctx.role == 'worker' else 'deploy/compose.yaml')
    results = check_env_file(ctx.env_file, values, required_variables(compose), environ)
    results.append(check_disk('data directory', ctx.data_root, usage))
    results.append(check_disk('docker storage', Path(docker_root or '/var/lib/docker'), usage))
    if ctx.role != 'worker':
        if (ctx.data_root / 'workers.backend').exists():
            stale = worker_registry.defined_outside_block(text)
            results.append(ok('worker registry', 'in the database (`sysfield worker list --admin …`); changes apply to the running services') if not stale else
                           warn('worker registry', f'in the database, but {", ".join(sorted(set(stale)))} is still set in the environment file and is ignored; remove it'))
            results.append(warn('worker reachability', 'not probed from here: the tokens are only in the database; `worker-registry list` shows state'))
        registry_path = ctx.data_root / 'workers.json'
        in_db = (ctx.data_root / 'workers.backend').exists()
        results += [] if in_db else check_registry_source(text, registry_path)
        registry = None if in_db else (worker_registry.load(registry_path) if registry_path.exists() else None)
        if registry is None and not in_db and any(k in values for k in worker_registry.VARIABLES):
            try:
                registry = worker_registry.from_variables(worker_registry.parse_env_values(text))
            except (ValueError, KeyError) as error:
                results.append(fail('worker registry', f'cannot read the hand-written variables: {error}'))
        if registry is not None:
            results += check_workers(registry, probe)
        results += check_api(ctx.api_url, get)
        detector_root = ctx.data_root / 'detector'
        if detector_root.is_dir():
            for directory in sorted(p for p in detector_root.iterdir() if p.is_dir()):
                results += check_detector(directory, get=get, report=report, credentials=credentials)
    if container_lines is not None:
        results += check_containers(container_lines)
    for result in results:
        out(result.line())
    good, warned, failed = summarize(results)
    out(f'{good} ok, {warned} warnings, {failed} failures')
    return 2 if failed else 0
