"""Independent public applications and the existing match deployment boundary."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import shlex
import signal
import subprocess
import time

from compose import BASE_COMPOSE, compose_argv, preflight
from instance import ROOT, PROJECT_PATTERN, resolve_instance

APPS = ('website', 'benchmark', 'match')
PORTS = {'website': 4321, 'benchmark': 4322, 'match': 5173}


def select_apps(value: str) -> tuple[str, ...]:
    selected = tuple(dict.fromkeys(value.split()))
    if not selected or set(selected) - set(APPS):
        raise ValueError('APPS must select website, benchmark and/or match')
    return selected


def development_environment(apps, host, ports, environment):
    result = dict(environment)
    for name in APPS:
        target = 'website' if name == 'benchmark' and name not in apps else name
        result.setdefault(f'PUBLIC_{name.upper()}_ORIGIN', f'http://{host}:{ports[target]}')
    return result


def deployment_plan(action, apps, *, env_file, public_env, public_project):
    """Plan argv/env pairs without reading competition settings for public apps."""
    if not PROJECT_PATTERN.fullmatch(public_project):
        raise ValueError('invalid PUBLIC_PROJECT')
    actions = {
        'deploy': ['up', '-d', '--build', '--wait', '--wait-timeout', '120'],
        'stop': ['stop'], 'status': ['ps', '-a'],
        'logs': ['logs', '--follow', '--tail', '100'],
    }
    plans = []
    public = [app for app in apps if app != 'match']
    if public:
        public_env = Path(public_env).resolve() if public_env else Path('/dev/null')
        if not public_env.is_file() and public_env != Path('/dev/null'):
            raise ValueError(f'public environment file does not exist: {public_env}')
        environment = dict(os.environ, COMPOSE_PROFILES='', COMPOSE_PROJECT_NAME=public_project)
        environment.pop('COMPOSE_FILE', None)
        command = ['docker', 'compose', '--project-name', public_project,
                   '--env-file', str(public_env), '-f', str(ROOT / 'deploy/public.compose.yaml')]
        plans.append((command + actions[action] + public, environment))
    if 'match' in apps:
        ctx = resolve_instance(project=None, env_file=Path(env_file), caller_cwd=ROOT,
                               environ=os.environ)
        if public and public_project == ctx.project:
            raise ValueError('PUBLIC_PROJECT must differ from the match instance project')
        command = compose_argv(ctx, compose_files=(BASE_COMPOSE, ROOT / 'deploy/match.compose.yaml'),
                               args=actions[action] + ([] if action == 'deploy' else ['web']))
        plans.append((command, ctx.environment()))
    return plans


def run_group(commands):
    """Keep development/log followers together, including their process trees."""
    processes = []
    previous = {}
    def interrupted(_signum, _frame):
        raise KeyboardInterrupt
    try:
        for sig in (signal.SIGINT, signal.SIGTERM):
            previous[sig] = signal.signal(sig, interrupted)
        for command, environment, cwd in commands:
            processes.append(subprocess.Popen(command, env=environment, cwd=cwd, start_new_session=True))
        while True:
            for process in processes:
                code = process.poll()
                if code is not None:
                    return code if code else 1
            time.sleep(0.1)
    except KeyboardInterrupt:
        return 130
    finally:
        for process in processes:
            try:
                os.killpg(process.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
        deadline = time.monotonic() + 5
        for process in processes:
            try:
                process.wait(timeout=max(0.01, deadline - time.monotonic()))
            except subprocess.TimeoutExpired:
                pass
        # A package-manager parent can exit before its grandchildren.
        for process in processes:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            process.wait()
        for sig, handler in previous.items():
            signal.signal(sig, handler)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('dev', 'build', 'deploy', 'stop', 'status', 'logs'))
    parser.add_argument('--apps', required=True)
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--public-env', default=None)
    parser.add_argument('--public-project', default='sysfield-public')
    parser.add_argument('--pnpm', default='pnpm')
    parser.add_argument('--host', default='127.0.0.1')
    for app, port in PORTS.items():
        parser.add_argument(f'--{app}-port', type=int, default=port)
    args = parser.parse_args()
    try:
        apps = select_apps(args.apps)
        if args.action in ('dev', 'build'):
            pnpm = shlex.split(args.pnpm)
            if not pnpm:
                raise ValueError('PNPM cannot be empty')
            commands = []
            ports = [getattr(args, f'{app}_port') for app in apps]
            if len(set(ports)) != len(ports) or any(not 1 <= port <= 65535 for port in ports):
                raise ValueError('selected development ports must be distinct and between 1 and 65535')
            dev_environment = development_environment(apps, args.host,
                {name: getattr(args, f'{name}_port') for name in APPS}, os.environ)
            for app, port in zip(apps, ports):
                command = pnpm + ['--filter', f'@sysfield/{app}', args.action]
                if args.action == 'dev':
                    command += ['--host', args.host, '--port', str(port)]
                    if app != 'website':
                        command += ['--strictPort']
                    print(f'{app}: http://{args.host}:{port}' +
                          ('/match/' if app == 'match' else '/benchmark/' if app == 'benchmark' else '/'), flush=True)
                commands.append((command, dev_environment if args.action == "dev" else dict(os.environ), ROOT))
            if args.action == 'dev':
                return run_group(commands)
            for command, environment, cwd in commands:
                subprocess.run(command, env=environment, cwd=cwd, check=True)
            return 0
        plans = deployment_plan(args.action, apps, env_file=args.env_file,
                                public_env=args.public_env, public_project=args.public_project)
        # Validate every selected deployment before starting any of them.
        for command, environment in plans:
            prefix = command[:command.index('-f') + 2]
            if command.count('-f') > 1:
                last_file = len(command) - 1 - command[::-1].index('-f')
                prefix = command[:last_file + 2]
            subprocess.run(prefix + ['config', '--quiet'], cwd=ROOT, env=environment, check=True)
        if args.action == 'deploy' and 'match' in apps:
            ctx = resolve_instance(project=None, env_file=args.env_file, caller_cwd=ROOT, environ=os.environ)
            preflight(ctx, services=('web',))
        if args.action == 'logs':
            return run_group([(cmd, env, ROOT) for cmd, env in plans])
        for command, environment in plans:
            subprocess.run(command, cwd=ROOT, env=environment, check=True)
        return 0
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        # Avoid echoing env content or a command containing configuration values.
        print(f'Application operation failed: {error}', file=__import__('sys').stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
