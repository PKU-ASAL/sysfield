"""Command dispatch for `sysfield worker`; the logic lives in worker_join and worker_registry."""
from __future__ import annotations

import argparse
import json
from pathlib import Path

import worker_join
import worker_registry as registry

RESTART_HINT = ('A changed registry takes effect when `api` and `gateway` are recreated. Do that when no environment is '
                'being created and nobody is submitting: `docker compose --dry-run up -d --no-deps api gateway` first, '
                'then the same without --dry-run (see docs/operations.md). Nothing was restarted.')
REVISION_HINT = 'A new worker has no published scenario revisions yet: re-run `./sysfield scenario import` so every worker holds the same ones.'


def workers_file(args, ctx) -> Path:
    return (args.workers_file or (ctx.data_root / 'workers.json')).expanduser()


def run_init(args, out=print) -> None:
    env = {'advertise': args.advertise, 'endpoint': args.endpoint or args.advertise, 'ingest_url': args.control_url,
           'sysbox_image': args.sysbox_image, 'backend_image': args.image, 'tetragon_image': args.tetragon_image or '',
           'observation_volume_id': args.obs_volume_id or '', 'data_dir': args.data_dir, 'project': args.project}
    if args.tetragon_image and not (args.obs_volume_id and args.control_url):
        raise ValueError('observation needs --obs-volume-id and --control-url (the control plane gateway address)')
    worker_join.init(args.name, env_path=args.env_out, join_path=args.join_out, out=out, **env)
    out('next on this host: ./sysfield sysbox prepare --env-file ' + str(args.env_out) +
        ', then bring up sysbox-postgres and sysbox-api, ./sysfield sysbox enroll, then the rest (docs/distributed-runtime.md)')


def run_control(args, ctx, out=print) -> None:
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
