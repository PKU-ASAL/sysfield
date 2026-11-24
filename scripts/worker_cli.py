"""Command dispatch for `sysfield worker`; the logic lives in worker_join and worker_registry."""
from __future__ import annotations

import hashlib
import re
import sys
import argparse
import json
from pathlib import Path

import worker_join
import worker_registry as registry

RESTART_HINT = ('A changed registry takes effect when `api` and `gateway` are recreated. Do that when no environment is '
                'being created and nobody is submitting: `docker compose --dry-run up -d --no-deps api gateway` first, '
                'then the same without --dry-run (see docs/guides/workers.md). Nothing was restarted.')
REVISION_HINT = 'A new worker has no published scenario revisions yet: re-run `./sysfield scenario import` so every worker holds the same ones.'


def workers_file(args, ctx) -> Path:
    return (args.workers_file or (ctx.data_root / 'workers.json')).expanduser()


def source_release(root: Path | None = None) -> str:
    """Which source revision the control plane is on, for the operator to compare; 'unknown' outside a checkout."""
    import subprocess
    try:
        done = subprocess.run(['git', 'describe', '--tags', '--always', '--dirty'], cwd=root or RELEASE_FILE.parent,
                              capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        return 'unknown'
    return done.stdout.strip() if done.returncode == 0 and done.stdout.strip() else 'unknown'


def run_bundle(args, out=print) -> None:
    """Pack what a worker host needs, plus the control plane's own values, into one archive."""
    import worker_bundle
    env = worker_join.parse_env(args.env_file.read_text(encoding='utf-8')) if args.env_file.is_file() else {}
    release = worker_bundle.release_manifest(
        control_url=args.control_url,
        backend_image=args.image or env.get('SYSFIELD_IMAGE', ''),
        sysbox_image=args.sysbox_image or env.get('SYSBOX_IMAGE') or 'sysbox:runtime-release',
        observation_image=args.tetragon_image or env.get('SYSFIELD_TETRAGON_IMAGE') or 'sysfield-tetragon-source:local',
        release=source_release())
    data = worker_bundle.build(release)
    with open(args.output, 'xb') as stream:
        stream.write(data)
    out(f'wrote {args.output} sha256:{hashlib.sha256(data).hexdigest()}')
    out('copy it to each worker host, extract it into one fixed directory, then run `./sysfield worker init` there')


RELEASE_FILE = Path(__file__).resolve().parent.parent / 'release.json'
RELEASE_SCHEMA = 'sysfield.worker-release.v1'


def load_release(path: Path = RELEASE_FILE) -> dict:
    """The control plane's values shipped in the bundle; {} when this host was not set up from one."""
    try:
        record = json.loads(path.read_text(encoding='utf-8'))
    except FileNotFoundError:
        return {}
    if not isinstance(record, dict) or record.get('schema') != RELEASE_SCHEMA:
        raise ValueError(f'{path} is not a worker release record')
    return record


def run_init(args, out=print, release: dict | None = None) -> None:
    release = load_release() if release is None else release
    images = release.get('images', {})
    image = args.image or images.get('backend')
    sysbox_image = args.sysbox_image or images.get('sysbox')
    if not image or not sysbox_image:
        raise ValueError('--image and --sysbox-image are required when this host has no release.json from `worker bundle`')
    # Observation and the service probe are part of every worker. The bundle supplies the pinned source image and
    # the gateway address; the operator supplies what only this host knows, the observation volume.
    if args.no_observe:
        if args.obs_volume_id or args.tetragon_image:
            raise ValueError('--no-observe cannot be combined with --obs-volume-id or --tetragon-image')
        tetragon_image, control_url = None, args.control_url
    else:
        tetragon_image = args.tetragon_image or images.get('observation_source')
        control_url = args.control_url or release.get('control_url')
        if not (tetragon_image and args.obs_volume_id and control_url):
            raise ValueError('observation is on by default and needs --obs-volume-id (this host\'s observation volume), '
                             'plus the source image and gateway address from release.json (or --tetragon-image and '
                             '--control-url); pass --no-observe to run without it')
    env = {'advertise': args.advertise, 'endpoint': args.endpoint or args.advertise, 'ingest_url': control_url,
           'sysbox_image': sysbox_image, 'backend_image': image, 'tetragon_image': tetragon_image or '',
           'observation_volume_id': args.obs_volume_id or '', 'data_dir': args.data_dir, 'project': args.project}
    worker_join.init(args.name, env_path=args.env_out, join_path=args.join_out, out=out, **env)
    out('next on this host: ./sysfield worker up --env-file ' + str(args.env_out))


DATABASE_MARKER = 'workers.backend'


def database_mode(ctx) -> bool:
    """True once the registry has been imported into the database (`worker import`); from then on the database is
    the only source and these commands change it there, live, instead of rewriting files."""
    if (getattr(ctx, 'settings', None) or {}).get('SYSFIELD_WORKER_REGISTRY', '').strip() == 'database':
        return True  # a new deployment declares it from the start; no import ever happens
    try:
        return (ctx.data_root / DATABASE_MARKER).read_text(encoding='utf-8').strip() == 'database'
    except OSError:
        return False


def registry_command(ctx, action: str, *extra: str, run=None, stdin: str | None = None) -> str:
    """Run the one-shot `worker-registry` command in the api image, which reads the database directly.

    `stdin` is how a secret-bearing file reaches the container: not on the command line (visible in `ps`), not in
    the environment (visible in `docker inspect`), and not as a bind mount, whose owner and mode would have to match
    the user the image runs as."""
    import compose
    run = run or (lambda *a, **k: compose.run(ctx, *a, capture_output=True, **k).stdout)
    options = {} if stdin is None else {'input': stdin}
    return run('run', '--rm', '--no-deps', '-T', 'api', 'worker-registry', action, *extra, **options)


def run_database(args, ctx, out=print, run=None) -> None:
    action = args.action
    if not args.admin:
        raise ValueError('--admin is required: the change is stored under that administrator')
    if action == 'add':
        return add_to_database(args, ctx, out, run)
    if action in ('cordon', 'uncordon', 'retire', 'capacity'):
        if not (args.reason or '').strip():
            raise ValueError('--reason is required: it is stored with the change')
        positional = [args.name] + ([str(args.value)] if action == 'capacity' else [])
        flags = ['--carry-residue'] if action == 'retire' and getattr(args, 'carry_residue', False) else []
        out(registry_command(ctx, action, *positional, '--admin', args.admin, '--reason', args.reason, *flags, run=run).strip())
    elif action == 'list':
        out(registry_command(ctx, 'list', '--admin', args.admin, run=run).strip())
    else:
        raise ValueError(f'{action} is not available once the registry is in the database')


def default_scenario_dirs() -> list:
    import lib
    return [lib.SCENARIOS_ROOT / 'prod', lib.SCENARIOS_ROOT / 'test']


def read_join(source: str) -> str:
    """The join record from a file, or from standard input when the source is `-` (for example piped over ssh)."""
    if source == '-':
        return sys.stdin.read()
    return Path(source).read_text(encoding='utf-8')


def add_to_database(args, ctx, out, run=None, publish=None, opener=None) -> None:
    """Register a worker as pending, put the scenario revisions campaigns still need onto it, then activate it.

    Safe to repeat: a worker already pending is resumed rather than refused, and publishing a revision is
    idempotent. The worker only becomes active when every needed revision is in place and matched.
    """
    import json
    import worker_backfill
    join_text = read_join(args.join_file)
    record = registry.validate_join(json.loads(join_text))
    name = record['name']
    entry = registry.entry_from_join(record)
    if 'sla' in record:
        entry['blackbox_url'] = record['sla']['blackbox_url']
    if not args.no_probe:
        problems = registry.probe(entry, name)
        if problems:
            raise ValueError(f'not registering {name}: ' + '; '.join(problems))
    listing = registry_command(ctx, 'list', '--admin', args.admin, run=run)
    state = next((line.split('\t')[1] for line in listing.splitlines() if line.split('\t')[0] == name), None)
    if state == 'pending':
        out(f'{name} is already registered and pending: resuming')
    elif state is not None:
        raise ValueError(f'{name} is already registered ({state})')
    else:
        out(registry_command(ctx, 'add', '--join-file', '-', '--admin', args.admin, run=run, stdin=join_text).strip())
    needed = [json.loads(line) for line in registry_command(ctx, 'revisions', '--admin', args.admin, run=run).splitlines() if line.strip().startswith('{')]
    out(f'{len(needed)} scenario revisions are needed on {name}')
    if needed:
        dirs = [Path(d) for d in (args.scenarios or [])] or default_scenario_dirs()
        bundles = worker_backfill.load_bundles(dirs, warn=out)
        kwargs = {'publish': publish} if publish else {}
        worker_backfill.backfill(needed, bundles, record['sysbox']['url'], record['sysbox']['token'], out=out, **kwargs)
    out(registry_command(ctx, 'activate', name, '--admin', args.admin, '--reason', 'scenario revisions in place', run=run).strip())
    out('Running api and gateway will start using it within seconds; no restart is needed.')


def check_import_is_complete(ctx, admin, run) -> None:
    """Refuse to import when the container would see fewer observation links than the operator's file names.

    The import runs in the api image, so it only sees the variables the api service is given. A variable it was
    not given used to be dropped silently, leaving workers whose observation could never be read."""
    import json
    try:
        values = registry.parse_env_values(ctx.env_file.read_text(encoding='utf-8'))
    except OSError:
        return  # no environment file to compare with (variables come from the process environment)
    raw = values.get('SYSFIELD_OBSERVATION_WORKERS_JSON', '')
    wanted = len(json.loads(raw)) if raw.strip() else 0
    seen = registry_command(ctx, 'import', '--admin', admin, '--dry-run', run=run)
    match = re.search(r'(\d+) with an observation link', seen or '')
    got = int(match.group(1)) if match else None
    if got is not None and got != wanted:
        raise ValueError(f'the import would register {got} observation links but {ctx.env_file} names {wanted}: '
                         'the api service is not given SYSFIELD_OBSERVATION_WORKERS_JSON. Nothing was imported.')


def run_import(args, ctx, out=print, run=None) -> None:
    """Move the registry from the four environment variables into the database. The command runs in the api
    container, so it reads exactly the variables the control plane starts with, and refuses unless they can be
    reproduced exactly."""
    if database_mode(ctx):
        raise ValueError('the registry is already in the database')
    check_import_is_complete(ctx, args.admin, run)
    out(registry_command(ctx, 'import', '--admin', args.admin, run=run).strip())
    ctx.data_root.mkdir(parents=True, exist_ok=True)
    (ctx.data_root / DATABASE_MARKER).write_text('database\n', encoding='utf-8')
    out('Next: recreate api and gateway once, then delete the four SYSFIELD_*_WORKERS/URLS variables '
        '(and the managed block) from the environment file. After that, changes apply to the running services.')


def run_control(args, ctx, out=print) -> None:
    if args.action == 'import':
        return run_import(args, ctx, out)
    if database_mode(ctx):
        return run_database(args, ctx, out)
    path = workers_file(args, ctx)
    reg = registry.load(path)
    action = args.action
    if action == 'list':
        for name in sorted(reg['workers']):
            w = reg['workers'][name]
            out(f"{name}: sysbox {w['sysbox']['url']} capacity={w.get('capacity', 0)} cordoned={w.get('cordoned', False)} "
                f"observation={'yes' if 'observation' in w else 'no'}")
        if not reg['workers']:
            out('no workers registered')
        return
    if action == 'adopt':
        text = ctx.env_file.read_text(encoding='utf-8')
        values = registry.parse_env_values(text)
        adopted = registry.from_variables(values)
        if not registry.same_meaning(values, adopted):
            raise ValueError('the adopted registry would not render to the variables now in the environment file; nothing changed')
        out(f'would register {", ".join(sorted(adopted["workers"]))} in {path} and replace the hand-written variables by a managed block')
        if args.dry_run:
            return
        if path.exists() and registry.load(path)['workers']:
            raise ValueError(f'{path} already has workers; adopt only starts a registry')
        registry.save(path, adopted)
        stripped = registry.strip_variables(text)
        saved = ctx.env_file.with_name(ctx.env_file.name + '.pre-adopt')
        saved.write_text(text, encoding='utf-8')
        saved.chmod(0o600)
        registry.write_env(ctx.env_file, adopted, backup=False, base_text=stripped)
        out(f'adopted; the original is kept in {saved}. {RESTART_HINT}')
        return
    if action == 'add':
        record = json.loads(Path(args.join_file).read_text(encoding='utf-8'))
        registry.add(reg, record)
        name = record['name']
        if not args.no_probe:
            problems = registry.probe(reg['workers'][name], name)
            if problems:
                raise ValueError(f'not registering {name}: ' + '; '.join(problems) +
                                 ' (a worker that does not answer would stop the control plane from starting; --no-probe skips this check)')
        registry.save(path, reg)
        saved = registry.write_env(ctx.env_file, reg)
        out(f'registered {name} in {path}; the managed block in {ctx.env_file} is updated' + (f' (previous copy: {saved})' if saved else ''))
        out(RESTART_HINT)
        out(REVISION_HINT)
        return
    name = args.name
    if action == 'retire':
        raise ValueError('retire needs the database registry: run `./sysfield worker import` first (a file registry has no record of what the worker still holds)')
    if action == 'cordon':
        registry.set_cordon(reg, name, True)
    elif action == 'uncordon':
        registry.set_cordon(reg, name, False)
    elif action == 'capacity':
        registry.set_capacity(reg, name, args.value)
    else:
        raise ValueError(f'unknown action {action}')
    registry.save(path, reg)
    saved = registry.write_env(ctx.env_file, reg)
    out(f'{action} {name}: {path} and the managed block in {ctx.env_file} are updated' + (f' (previous copy: {saved})' if saved else ''))
    out(RESTART_HINT)
