"""`sysfield detector up | publish | down | status`: one detector + scorer pair per campaign.

A pair is an ordinary Compose project of deploy/detector/compose.yaml. This module only
prepares what the project needs, and never changes the main stack:

* a directory `<data root>/detector/<campaign>/` holding `detector.env` and `secrets/`;
* the two secrets the pair generates itself;
* the two platform credentials, issued by the one-shot `issue-service-credential`
  command on behalf of an approved administrator (the token goes straight into a file);
* the project, started in preview. Publishing is a separate, confirmed step.

Re-running `up` is safe: existing secrets, credentials, the host port and the scorer mode are kept.
"""
from __future__ import annotations

import json
import os
import re
import secrets
import subprocess
import sys
import time
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Callable
from urllib.request import urlopen

ROOT = Path(__file__).resolve().parents[1]
DETECTOR_COMPOSE = ROOT / 'deploy/detector/compose.yaml'
CAMPAIGN = re.compile(r'[A-Za-z0-9][A-Za-z0-9_-]{0,62}\Z')
PROFILES = (('detector', 'detector-platform-token'), ('scorer', 'scorer-platform-token'))
OWN_SECRETS = ('detector-api-token', 'detector-cursor-key')
DEFAULT_UID = 10001
FIRST_PORT = 39920
MODES = ('preview', 'publish')

def compose_files() -> list[str]:
    """The Compose files of the pair: this one always, plus any an operator adds.

    `DETECTOR_COMPOSE_FILES` is for deployments the default file cannot serve — a control plane whose API and audit
    entrance listen on loopback only, which a container on a Compose bridge cannot reach. Adding a file that puts the
    pair on the host network is better than widening a listener. Entries are separated by `:`; empty ones are ignored."""
    extra = [entry for entry in (part.strip() for part in os.environ.get('DETECTOR_COMPOSE_FILES', '').split(':')) if entry]
    return ['-f', str(DETECTOR_COMPOSE), *[item for path in extra for item in ('-f', path)]]


# Runs a Compose command against the *main* stack (the one that has the `api` service).
MainCompose = Callable[..., subprocess.CompletedProcess]


@dataclass(frozen=True)
class Layout:
    campaign: str
    project: str
    root: Path

    @property
    def secrets(self) -> Path:
        return self.root / 'secrets'

    @property
    def env(self) -> Path:
        return self.root / 'detector.env'

    def compose(self, *args: str) -> list[str]:
        return ['docker', 'compose', '-p', self.project, '--env-file', str(self.env),
                '--profile', 'scoring', *compose_files(), *args]


def validate_campaign(campaign: str) -> str:
    if not CAMPAIGN.fullmatch(campaign):
        raise ValueError('campaign id must be letters, digits, - and _ (at most 63 characters)')
    return campaign


def project_name(instance_project: str, campaign: str) -> str:
    safe = re.sub(r'[^a-z0-9_-]', '-', campaign.lower())
    return f'{instance_project}-detector-{safe}'


def layout(instance_project: str, data_root: Path, campaign: str, root: Path | None = None) -> Layout:
    validate_campaign(campaign)
    return Layout(campaign, project_name(instance_project, campaign),
                  (root or data_root / 'detector' / campaign).resolve())


def parse_env(text: str) -> dict[str, str]:
    values = {}
    for line in text.splitlines():
        line = line.strip()
        if line and not line.startswith('#') and '=' in line:
            key, _, value = line.partition('=')
            values[key.strip()] = value.strip()
    return values


def render_env(values: dict[str, str]) -> str:
    for key, value in values.items():
        if '\n' in value or '\r' in value:
            raise ValueError(f'{key} must be a single line')
    return ''.join(f'{key}={value}\n' for key, value in values.items())


def write_private(path: Path, text: str, uid: int, gid: int) -> None:
    """Replace a file atomically with mode 0640 and the service owner."""
    temp = path.with_name('.' + path.name + '.tmp')
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o640)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as handle:
            handle.write(text)
        os.chmod(temp, 0o640)
        chown(temp, uid, gid)
        os.replace(temp, path)
    finally:
        temp.unlink(missing_ok=True)


def chown(path: Path, uid: int, gid: int) -> None:
    if os.geteuid() == 0:
        os.chown(path, uid, gid)


def default_owner() -> tuple[int, int]:
    """root writes for the image's own user; anyone else writes as themselves (and the pair runs as them)."""
    return (DEFAULT_UID, DEFAULT_UID) if os.geteuid() == 0 else (os.getuid(), os.getgid())


def free_port(taken: set[int], first: int = FIRST_PORT) -> int:
    import socket
    port = first
    while port < first + 200:
        if port not in taken:
            with socket.socket() as probe:
                if probe.connect_ex(('127.0.0.1', port)) != 0:
                    return port
        port += 1
    raise ValueError('no free host port for the detector query API')


def build_env(existing: dict[str, str], *, image: str, campaign: str, platform_url: str, gateway_url: str,
              secrets_dir: Path, uid: int, gid: int, port: int, interval: str, scorer_interval: str) -> dict[str, str]:
    """The pair's configuration. Anything an operator already settled (port, mode) is kept."""
    mode = existing.get('BSCORE_MODE', 'preview')
    if mode not in MODES:
        raise ValueError(f'BSCORE_MODE in {secrets_dir.parent / "detector.env"} must be one of {", ".join(MODES)}')
    return {
        'DETECTOR_IMAGE': image,
        'DETECTOR_CAMPAIGN': campaign,
        'DETECTOR_PLATFORM_URL': platform_url,
        'DETECTOR_GATEWAY_URL': gateway_url,
        'DETECTOR_SECRET_DIR': str(secrets_dir),
        # The state volume belongs to the image's user, so the service always runs as it. Only the group follows
        # whoever owns the secret files (0640), which is how a non-root operator's secrets stay readable.
        'DETECTOR_UID': str(DEFAULT_UID),
        'DETECTOR_GID': str(gid),
        'DETECTOR_HOST_PORT': existing.get('DETECTOR_HOST_PORT') or str(port),
        'DETECTOR_INTERVAL': existing.get('DETECTOR_INTERVAL', interval),
        'BSCORE_MODE': mode,
        'BSCORE_INTERVAL': existing.get('BSCORE_INTERVAL', scorer_interval),
    }


def with_mode(text: str, mode: str) -> str:
    if mode not in MODES:
        raise ValueError(f'mode must be one of {", ".join(MODES)}')
    values = parse_env(text)
    values['BSCORE_MODE'] = mode
    return render_env(values)


def summarize_report(report: dict) -> dict:
    """What an operator needs to decide about publishing."""
    targets = report.get('targets') or {}
    errors = report.get('errors') or {}
    distribution: dict[int, int] = {}
    for entry in targets.values():
        distribution[entry['basis_points']] = distribution.get(entry['basis_points'], 0) + 1
    # An error is "Kind: why" (older reports: just "Kind"); the kinds stay short, the reasons are listed separately.
    return {'targets': len(targets), 'errors': len(errors),
            'error_kinds': sorted({value.split(':', 1)[0] for value in errors.values()}),
            'error_messages': sorted(set(errors.values()))[:5],
            'basis_points': dict(sorted(distribution.items())), 'calculated_at': report.get('calculated_at')}


def publish_blockers(summary: dict, *, now: datetime, max_age_seconds: float) -> list[str]:
    problems = []
    if summary['calculated_at'] is None:
        return ['the scorer has not produced a report yet']
    age = (now - datetime.fromisoformat(summary['calculated_at'])).total_seconds()
    if age > max_age_seconds:
        problems.append(f'the latest report is {int(age)} s old (limit {int(max_age_seconds)} s); wait for a fresh round')
    if summary['errors']:
        detail = '; '.join(summary.get('error_messages') or summary['error_kinds'])
        problems.append(f"the report has {summary['errors']} error(s): {detail}")
    if summary['targets'] == 0:
        problems.append('the report has no targets: is the B board configured for this campaign (publisher "scorer")?')
    return problems


def read_report(lay: Layout) -> dict | None:
    result = subprocess.run(lay.compose('exec', '-T', 'scorer', 'cat', '/data/report.json'),
                            capture_output=True, text=True)
    if result.returncode != 0:
        return None
    try:
        return json.loads(result.stdout)
    except ValueError:
        return None


def wait_healthy(port: int, timeout: float = 90.0) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with urlopen(f'http://127.0.0.1:{port}/healthz', timeout=3) as response:
                if response.status == 200:
                    return
        except OSError:
            pass
        time.sleep(2)
    raise ValueError(f'the detector did not become healthy on 127.0.0.1:{port} within {int(timeout)} s')


def up(lay: Layout, main: MainCompose, *, admin: str, image: str, platform_url: str, gateway_url: str,
       days: int = 30, build: bool = False, dry_run: bool = False, interval: str = '5',
       scorer_interval: str = '300', owner: tuple[int, int] | None = None, out=print) -> None:
    uid, gid = owner or default_owner()
    if dry_run:
        out(f'[dry-run] project {lay.project}, directory {lay.root}, owner {uid}:{gid}')
        out(f'[dry-run] would create {", ".join(OWN_SECRETS)}, issue credentials {", ".join(p for p, _ in PROFILES)} '
            f'for campaign {lay.campaign} as {admin}, write {lay.env}, and start detector then scorer in preview')
        return
    lay.root.mkdir(parents=True, exist_ok=True)
    lay.secrets.mkdir(exist_ok=True)
    for directory in (lay.root, lay.secrets):
        os.chmod(directory, 0o750)
        chown(directory, uid, gid)
    for name in OWN_SECRETS:
        path = lay.secrets / name
        if not path.exists():
            write_private(path, secrets.token_hex(32) + '\n', uid, gid)
    existing = parse_env(lay.env.read_text(encoding='utf-8')) if lay.env.exists() else {}
    expiries = {}
    for profile, filename in PROFILES:
        key = f'CREDENTIAL_EXPIRES_AT_{profile.upper()}'
        if (lay.secrets / filename).exists() and key in existing:
            expiries[key] = existing[key]
        elif not (lay.secrets / filename).exists():
            expiries[key] = (datetime.now(timezone.utc) + timedelta(days=days)).replace(microsecond=0).isoformat()
        out(f'issuing the {profile} credential for {lay.campaign}')
        main('run', '--rm', '--no-deps', '-T', '--user', f'{uid}:{gid}', '-v', f'{lay.secrets}:/out', 'api',
             'issue-service-credential', '--campaign', lay.campaign, '--profile', profile, '--admin', admin,
             '--days', str(days), '--out', f'/out/{filename}')
    taken = {int(p) for p in (existing.get('DETECTOR_HOST_PORT'),) if p}
    values = build_env(existing, image=image, campaign=lay.campaign, platform_url=platform_url,
                       gateway_url=gateway_url, secrets_dir=lay.secrets, uid=uid, gid=gid,
                       port=free_port(taken), interval=interval, scorer_interval=scorer_interval)
    values['CREDENTIAL_ADMIN'] = admin  # who the credentials were issued under; `doctor` asks the platform as this administrator
    values.update(expiries)  # the operator's own estimate; the platform's database holds the real value
    write_private(lay.env, render_env(values), uid, gid)
    if build:
        subprocess.run(lay.compose('build', 'detector'), cwd=ROOT, check=True)
    start = ('up', '-d', '--no-build', '--pull', 'never')
    subprocess.run(lay.compose(*start, 'detector'), cwd=ROOT, check=True)
    try:
        wait_healthy(int(values['DETECTOR_HOST_PORT']))
    except ValueError as error:
        logs = subprocess.run(lay.compose('logs', '--no-color', '--tail', '40', 'detector'), cwd=ROOT,
                              capture_output=True, text=True)
        raise ValueError(f'{error}\nlast detector log lines:\n{logs.stdout[-3000:]}{logs.stderr[-1000:]}') from None
    subprocess.run(lay.compose(*start, 'scorer'), cwd=ROOT, check=True)
    out(f'detector and scorer for {lay.campaign} are running (project {lay.project}, mode {values["BSCORE_MODE"]}).')
    out('next: on the campaign results page set the B-board publisher to "scorer" with accept_until not before the '
        'campaign closes; then check `sysfield detector status` and publish with `sysfield detector publish`.')


def status(lay: Layout, out=print) -> dict | None:
    subprocess.run(lay.compose('ps'), cwd=ROOT, check=False)
    report = read_report(lay)
    if report is None:
        out('no scorer report yet')
        return None
    summary = summarize_report(report)
    out(json.dumps(summary, ensure_ascii=False))
    return summary


def publish(lay: Layout, *, confirm: str, now: datetime | None = None, out=print) -> None:
    if confirm != lay.campaign:
        raise ValueError(f'to publish, confirm the campaign id: --confirm {lay.campaign}')
    values = parse_env(lay.env.read_text(encoding='utf-8')) if lay.env.exists() else {}
    if not values:
        raise ValueError(f'{lay.env} does not exist; run `sysfield detector up` first')
    if values.get('BSCORE_MODE') == 'publish':
        out('the scorer is already publishing; nothing to do')
        return
    report = read_report(lay)
    if report is None:
        raise ValueError('cannot read the scorer report; is the scorer running?')
    summary = summarize_report(report)
    out(json.dumps(summary, ensure_ascii=False))
    interval = float(values.get('BSCORE_INTERVAL', '300'))
    problems = publish_blockers(summary, now=now or datetime.now(timezone.utc), max_age_seconds=3 * interval + 60)
    if problems:
        raise ValueError('not publishing: ' + '; '.join(problems))
    uid, gid = int(values['DETECTOR_UID']), int(values['DETECTOR_GID'])
    write_private(lay.env, with_mode(lay.env.read_text(encoding='utf-8'), 'publish'), uid, gid)
    subprocess.run(lay.compose('up', '-d', '--no-deps', '--no-build', '--pull', 'never', 'scorer'), cwd=ROOT, check=True)
    out(f'the scorer for {lay.campaign} now publishes deductions; revert by editing BSCORE_MODE in {lay.env} and recreating it.')


def down(lay: Layout, *, purge_state: bool = False, out=print) -> None:
    if not lay.env.exists():
        raise ValueError(f'{lay.env} does not exist; nothing to stop')
    args = ['down', '--remove-orphans'] + (['-v'] if purge_state else [])
    subprocess.run(lay.compose(*args), cwd=ROOT, check=True)
    out('stopped' + ('; state volumes removed' if purge_state else '; state volumes kept'))
    out(f'the credentials stay valid until they expire or are revoked on the service-credentials page; secrets remain in {lay.secrets}')
