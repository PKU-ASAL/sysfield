#!/usr/bin/env python3
"""sysfield-match：服务运维、赛题导入与比赛联测。"""
from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / 'scripts'))

import compose
import detector
import doctor
import import_scenarios
import instance_init
import worker_cli
import worker_join
import worker_preflight
import lib
from instance import resolve_instance

OPERATIONS = {
    'up': '首次启动全栈（包含依赖）；--offline 只用本机已有镜像',
    'deploy': '构建并更新应用（不重启数据库或 WireGuard）',
    'down': '停止服务，保留数据卷',
    'status': '查看容器状态',
    'logs': '跟踪应用日志',
    'restart': '重启进程；更新代码或配置请用 deploy',
    'health': '检查网页入口、会话接口与 readiness',
    'config-check': '校验 Compose 配置，不输出密钥',
    'backup-db': '备份平台 PostgreSQL（不包含外部服务或环境资源）',
}


def _run(command: list[str]) -> None:
    subprocess.run(command, check=True)


def _env_file(path: Path) -> Path:
    return path.expanduser().resolve()


def _run_sysbox_step(args: argparse.Namespace, action: str) -> None:
    command = [sys.executable, str(REPO_ROOT / 'scripts' / 'sysbox_setup.py'), action,
               '--env-file', str(_env_file(args.env_file))]
    if args.project:
        command += ['--project', args.project]
    if getattr(args, 'identity', None):
        command += ['--identity', str(args.identity.expanduser().resolve())]
    _run(command)


def _make_operation(ctx, operation: str) -> None:
    _run(['make', '--no-print-directory', '-C', str(REPO_ROOT), operation,
          f'PROJECT={ctx.project}', f'ENV_FILE={ctx.env_file}'])


def _sysbox_image(ctx) -> str:
    result = compose.run(ctx, 'config', '--format', 'json', capture_output=True)
    try:
        return json.loads(result.stdout)['services']['sysbox-api']['image']
    except (KeyError, TypeError):
        raise ValueError('Compose 配置缺少 sysbox-api 服务或镜像') from None


def _ensure_sysbox_image(image: str, *, pull: bool) -> None:
    present = subprocess.run(['docker', 'image', 'inspect', image],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
    if present:
        return
    if not pull:
        raise ValueError(f'缺少 Sysbox 镜像 {image}；先拉取镜像或去掉 --no-pull')
    _run(['docker', 'pull', image])


def cmd_sysbox(args: argparse.Namespace) -> None:
    if args.action != 'bootstrap':
        _run_sysbox_step(args, args.action)
        return
    ctx = resolve_instance(project=args.project, env_file=args.env_file,
                           caller_cwd=Path.cwd(), environ=os.environ)
    image = _sysbox_image(ctx)
    print(f'Sysbox 镜像：{image}')
    _ensure_sysbox_image(image, pull=not args.no_pull)
    _run_sysbox_step(args, 'prepare')
    compose.preflight(ctx, services=('sysbox-api',))
    compose.run(ctx, 'up', '-d', '--pull', 'never', '--wait', '--wait-timeout', '120', 'sysbox-api')
    _run_sysbox_step(args, 'enroll')
    _run_sysbox_step(args, 'check')
    _make_operation(ctx, 'up')
    _make_operation(ctx, 'health')


def cmd_operation(args: argparse.Namespace) -> None:
    # Operations have one implementation, in Makefile. No scenario target calls back here.
    command = ['make', '--no-print-directory', '-C', str(REPO_ROOT), args.cmd]
    for option, variable in [('service', 'SERVICE'), ('tail', 'TAIL'), ('project', 'PROJECT'),
                             ('env_file', 'ENV_FILE'), ('profiles', 'PROFILES'), ('web_url', 'WEB_URL'), ('backup_dir', 'BACKUP_DIR')]:
        value = getattr(args, option, None)
        if value is not None:
            if option in {'service', 'profiles'}:
                value = ' '.join(value)
            elif option in {'env_file', 'backup_dir'}:
                value = str(Path(value).expanduser().resolve())
            command.append(f'{variable}={value}')
    if getattr(args, 'offline', False):
        command.append('OFFLINE=1')
    _run(command)


def cmd_script(args: argparse.Namespace) -> None:
    command = [sys.executable, str(REPO_ROOT / 'scripts' / args.script)]
    if args.script == 'cleanup.py':
        for option in ('project', 'env_file', 'timeout', 'api_url'):
            value = getattr(args, option, None)
            if value is not None:
                command += ['--' + option.replace('_', '-'), str(value)]
        _run(command)
        return
    ctx = resolve_instance(project=args.project, env_file=args.env_file,
                           caller_cwd=Path.cwd(), environ=os.environ)
    endpoint = args.api_url or ctx.settings.get('SYSFIELD_API_URL') or ctx.settings.get('SYSFIELD_AUTH_ORIGIN') or f"http://127.0.0.1:{ctx.settings.get('SYSFIELD_WEB_PORT') or '39888'}"
    command += [args.action, args.name if args.cmd == 'scenario' else args.file]
    if args.cmd == 'scenario' and args.action == 'up':
        command += ['--timeout', str(args.timeout)]
    if args.cmd == 'scenario' and args.campaign_id:
        command += ['--campaign-id', args.campaign_id]
    command += ['--api-url', endpoint]
    subprocess.run(command, env=ctx.environment(), check=True)


def positive_integer(value: str) -> int:
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError('必须是正整数')
    return number


def cmd_create_service(args: argparse.Namespace) -> None:
    scopes = [scope.strip() for scope in args.scopes.split(",") if scope.strip()]
    if not scopes:
        raise ValueError("至少需要一个 service scope")
    expires_at = datetime.now(timezone.utc) + timedelta(days=args.days)
    result = lib.http_json(
        f"{args.api_url.rstrip('/')}/v1/credentials",
        "POST",
        {
            "name": args.name,
            "service": args.service,
            "scopes": scopes,
            "expires_at": expires_at.isoformat(),
        },
        authenticated=True,
    )
    token = result.get("token")
    if not token:
        raise ValueError("服务端未返回 service token")
    if args.output:
        path = Path(args.output).expanduser()
        if path.exists() and not args.force:
            raise ValueError(f"token 文件已存在（使用 --force 覆盖）：{path}")
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(token + "\n", encoding="utf-8")
        path.chmod(0o600)
        print(f"service token 已写入 {path}（权限 0600；原文不会打印）")
    else:
        print(token)


def _worker_checks(ctx, *, pull: bool):
    env = worker_join.parse_env(ctx.env_file.read_text(encoding='utf-8'))
    return worker_preflight.run_checks(compose_run=lambda *a: compose.run(ctx, *a, capture_output=True), env=env,
                                       release=worker_cli.load_release(), pull=pull)


def worker_preflight_command(ctx, args: argparse.Namespace, out=print) -> None:
    """Read-only: what `worker up` would need, and what would stop it. Nothing is written or started."""
    checks = _worker_checks(ctx, pull=not args.no_pull)
    out(worker_preflight.render(checks))
    if worker_preflight.failed(checks):
        raise ValueError('preflight failed: fix the items marked FAIL')
    _run_sysbox_step(args, 'check')


def worker_up(ctx, args: argparse.Namespace, out=print) -> None:
    """Start one worker host from its worker.env: the five manual steps of the three-server guide, in order.

    Every step is idempotent (the Sysbox setup stages report "already done" and exit 0, and Compose only changes what
    differs), so running it again after a failure resumes instead of re-registering anything. Read-only checks run
    first and stop on conflicts, and missing images are pulled, before anything is written."""
    out('0/5 检查本机前提与镜像')
    runner = lambda *a: compose.run(ctx, *a, capture_output=True)  # noqa: E731
    worker_preflight.pull_missing(worker_preflight._run, worker_preflight.compose_images(runner), pull=not args.no_pull, out=out)
    checks = _worker_checks(ctx, pull=not args.no_pull)
    out(worker_preflight.render(checks))
    if worker_preflight.failed(checks):
        raise ValueError('preflight failed: fix the items marked FAIL, then run `worker up` again')
    out('1/5 只读检查本机 Sysbox 状态')
    _run_sysbox_step(args, 'check')
    out('2/5 准备签名宿主配置')
    _run_sysbox_step(args, 'prepare')
    out('3/5 启动 Sysbox 数据库与 API')
    compose.preflight(ctx, services=('sysbox-postgres', 'sysbox-api'))
    compose.run(ctx, 'up', '-d', '--pull', 'never', '--wait', '--wait-timeout', '120', 'sysbox-postgres', 'sysbox-api')
    out('4/5 注册并安装宿主身份（已有身份不会被覆盖）')
    _run_sysbox_step(args, 'enroll')
    _run_sysbox_step(args, 'check')
    out('5/5 启动本机其余服务（接入、子网库存、SLA 探测、观测）')
    compose.run(ctx, 'up', '-d', '--pull', 'never')
    out('完成。把 worker.join.json 交给控制面，然后在控制面运行 ./sysfield worker add --from worker.join.json')


def cmd_init(args: argparse.Namespace) -> None:
    template = (REPO_ROOT / '.env.example').read_text(encoding='utf-8')
    text, _ = instance_init.build_env(template, mode=args.mode, project=args.project, data_dir=args.data_dir,
                                      origin=args.origin, image=args.image, web_image=args.web_image,
                                      admin_username=args.admin_username)
    instance_init.write_new(args.output, text)
    print(f'wrote {args.output} (mode 0600): secrets are generated and never printed; the first administrator is '
          f'{args.admin_username}, its password is LOCAL_ADMIN_PASSWORD in that file (remove it after the first login)')
    if args.mode == 'control':
        print('next: ./sysfield config-check && ./sysfield up && ./sysfield doctor, then add workers (docs/get-started/distributed.md)')
    else:
        print('next: ./sysfield sysbox bootstrap (docs/get-started/single-host.md)')


def cmd_worker(args: argparse.Namespace) -> None:
    if args.action == 'bundle':
        worker_cli.run_bundle(args)
        return
    if args.action == 'init':
        worker_cli.run_init(args)
        return
    if args.action in ('up', 'preflight'):
        ctx = resolve_instance(project=args.project, env_file=_env_file(args.env_file), caller_cwd=Path.cwd(),
                               environ=os.environ)
        (worker_up if args.action == 'up' else worker_preflight_command)(ctx, args)
        return
    ctx = resolve_instance(project=args.project, env_file=_env_file(args.env_file), caller_cwd=Path.cwd(),
                           environ=os.environ)
    worker_cli.run_control(args, ctx)


def _detector_layout(args: argparse.Namespace):
    ctx = resolve_instance(project=args.project, env_file=_env_file(args.env_file), caller_cwd=Path.cwd(),
                           environ=os.environ)
    return ctx, detector.layout(ctx.project, ctx.data_root, args.campaign, args.root)


def cmd_detector(args: argparse.Namespace) -> None:
    ctx, lay = _detector_layout(args)
    if args.action == 'up':
        api_port = ctx.settings.get('SYSFIELD_API_HOST_PORT') or '39880'
        platform = args.platform_url or f'http://host.docker.internal:{api_port}'
        detector.up(lay, lambda *a, **k: compose.run(ctx, *a, **k), admin=args.admin,
                    image=args.image or os.environ.get('DETECTOR_IMAGE', 'sysfield-detector:local'),
                    platform_url=platform, gateway_url=args.gateway_url or platform.rsplit(':', 1)[0] + ':39882',
                    days=args.days, build=args.build, dry_run=args.dry_run, scorer_interval=str(args.scorer_interval))
    elif args.action == 'publish':
        detector.publish(lay, confirm=args.confirm or '')
    elif args.action == 'down':
        detector.down(lay, purge_state=args.purge_state)
    else:
        detector.status(lay)


def cmd_doctor(args: argparse.Namespace) -> None:
    ctx = resolve_instance(project=args.project, env_file=_env_file(args.env_file), caller_cwd=Path.cwd(),
                           environ=os.environ)

    def containers() -> str:
        return compose.run(ctx, 'ps', '--format', 'json', capture_output=True).stdout

    def report(directory: Path):
        return detector.read_report(detector.Layout(directory.name, detector.project_name(ctx.project, directory.name), directory))

    def credentials(directory: Path, values: dict):
        admin = values.get('CREDENTIAL_ADMIN')
        if not admin:
            return None
        try:
            out = compose.run(ctx, 'run', '--rm', '--no-deps', '-T', 'api', 'service-credential-status',
                              '--campaign', directory.name, '--admin', admin, capture_output=True).stdout
            return [json.loads(line) for line in out.splitlines() if line.strip().startswith('{')]
        except (subprocess.CalledProcessError, OSError, ValueError):
            return None

    root = subprocess.run(['docker', 'info', '--format', '{{.DockerRootDir}}'], capture_output=True, text=True)
    code = doctor.run(ctx, container_lines=None if args.no_containers else containers, report=report,
                      credentials=None if args.no_containers else credentials,
                      docker_root=root.stdout.strip() if root.returncode == 0 and root.stdout.strip() else None)
    raise SystemExit(code)


PASSTHROUGH = {('compose',): 'compose.py', ('scenario', 'images'): 'scenario_images.py'}



def _show_captured(error: subprocess.CalledProcessError) -> None:
    """A command whose output was captured (a one-shot container, say) failed: say what it printed.
    Without this the operator sees only an exit status."""
    for stream in (error.stdout, error.stderr):
        text = stream.decode('utf-8', 'replace') if isinstance(stream, bytes) else (stream or '')
        if text.strip():
            print(text.rstrip(), file=sys.stderr)

def main() -> None:
    parser = argparse.ArgumentParser(prog='sysfield', description=__doc__)
    sub = parser.add_subparsers(dest='cmd')
    for name, description in OPERATIONS.items():
        operation = sub.add_parser(name, help=description)
        operation.add_argument('--profiles', nargs='*', default=None, help='选择服务层；空列表仅启动基础服务')
        operation.add_argument('--project', help='Compose 项目名（默认读取环境文件中的实例配置）')
        operation.add_argument('--env-file', help='环境配置路径（默认仓库 .env）')
        if name in {'up', 'deploy', 'down', 'status', 'logs', 'restart'}:
            operation.add_argument('--service', nargs='+', help='一个或多个 Compose 服务名')
        if name == 'up':
            operation.add_argument('--offline', action='store_true',
                                   help='只用本机已有镜像：不构建、不拉取（没有出站网络的机器；镜像须已 docker load）')
        if name == 'logs':
            operation.add_argument('--tail', type=positive_integer, help='初始日志行数（默认 100）')
        if name in {'health', 'deploy'}:
            operation.add_argument('--web-url', help='健康检查地址（默认 http://127.0.0.1:39888）')
        if name == 'backup-db':
            operation.add_argument('--backup-dir', help='备份目录（默认 .sysfield/backups）')
        operation.set_defaults(func=cmd_operation)

    scenario = sub.add_parser('scenario', help='导入赛题、列出模板或运行单题联测')
    actions = scenario.add_subparsers(dest='action', required=True)
    importer = actions.add_parser('import', help='发布赛题，不建赛或启动参赛环境')
    import_scenarios.add_import_arguments(importer)
    importer.set_defaults(func=import_scenarios.run_import)
    checker = actions.add_parser('preflight', help='只读检查目标运行宿主上的场景制品')
    checker.add_argument('--dir', type=Path, required=True)
    def check_scenario(args):
        from scenario_preflight import preflight
        preflight(args.dir.expanduser().resolve())
    checker.set_defaults(func=check_scenario)
    templates = actions.add_parser('templates' , help='列出可导入的内置模板')
    templates.set_defaults(func=lambda args: import_scenarios.list_templates())
    images = actions.add_parser('images', help='核对或准备赛题镜像（参数同 scripts/scenario_images.py）')
    images.add_argument('image_args', nargs=argparse.REMAINDER)
    images.set_defaults(func=lambda args: _run([sys.executable, str(REPO_ROOT / 'scripts/scenario_images.py'), *args.image_args]))
    for action, description in [('up', '发布、建赛、开赛并等就绪'), ('down', '归档联测比赛'),
                                ('status', '查询联测状态'), ('clean', '删除联测环境和比赛记录')]:
        item = actions.add_parser(action, help=description)
        item.add_argument('-s', '--name', required=True)
        item.add_argument('--api-url')
        item.add_argument('--project')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        if action == 'up':
            item.add_argument('--timeout', type=positive_integer, default=900)
        item.add_argument('--campaign-id', help='Explicit campaign ID for up/down/status/clean')
        item.set_defaults(func=cmd_script, script='scenario.py')

    for name, description in [('campaign', '多队多题比赛脚本')]:
        item = sub.add_parser(name, help=description)
        item.add_argument('action', choices=['up', 'down', 'status', 'clean'])
        item.add_argument('-f', '--file', required=True)
        item.add_argument('--api-url')
        item.add_argument('--project')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        item.set_defaults(func=cmd_script, script=f'{name}.py')

    sysbox = sub.add_parser('sysbox', help='Sysbox 宿主身份初始化与首次启动')
    sysbox_actions = sysbox.add_subparsers(dest='action', required=True)
    for action, description in [('check', '只读检查初始化阶段、缺失项与冲突'),
                                ('prepare', '生成签名宿主配置，不注册身份'),
                                ('enroll', '注册并安装宿主身份，不覆盖已存在身份'),
                                ('reconfigure', '停机后重新发布生成的 Sysbox 配置，不动密钥与身份')]:
        item = sysbox_actions.add_parser(action, help=description)
        item.add_argument('--project', help='Compose 项目名（默认读取环境文件中的实例配置）')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        if action == 'enroll':
            item.add_argument('--identity', type=Path,
                              help='显式指定本实例此前注册的身份文件；不会轮换身份')
        item.set_defaults(func=cmd_sysbox)
    bootstrap = sysbox_actions.add_parser('bootstrap', help='首次启动：准备、注册 Sysbox 身份并启动全栈')
    bootstrap.add_argument('--project', help='Compose 项目名（默认读取环境文件中的实例配置）')
    bootstrap.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
    bootstrap.add_argument('--no-pull', action='store_true', help='只在镜像已存在时启动；缺镜像时报错而不是拉取')
    bootstrap.set_defaults(func=cmd_sysbox)

    migration = sub.add_parser('migrate-config', help='离线转换旧配置并保留实例/卷身份，不执行部署')
    migration.add_argument('--source', type=Path, required=True)
    migration.add_argument('--output', type=Path, required=True)
    def migrate_configuration(args):
        from migrate_config import convert
        convert(args.source, args.output)
    migration.set_defaults(func=migrate_configuration)

    state = sub.add_parser('state', help='运行状态预检、离线复制和备份校验')
    state.add_argument('state_args', nargs=argparse.REMAINDER)
    state.set_defaults(func=lambda args: _run([sys.executable, str(REPO_ROOT / 'scripts/state_migration.py'), *args.state_args]))

    init_cmd = sub.add_parser('init', help='生成控制面 .env：随机密钥、数据目录、公开地址与镜像；不启动任何东西')
    init_cmd.add_argument('--mode', choices=instance_init.MODES, required=True,
                          help='control：纯控制面（worker 另行加入）；single：单机，本机带一套 Sysbox 与观测')
    init_cmd.add_argument('--origin', required=True, help='对外的唯一访问地址，如 https://match.example.edu（无尾斜杠）')
    init_cmd.add_argument('--data-dir', required=True, help='实例数据根目录（绝对路径，放在大盘上）')
    init_cmd.add_argument('--image', required=True, help='后端发布镜像 SYSFIELD_IMAGE')
    init_cmd.add_argument('--web-image', required=True, help='网页入口发布镜像 SYSFIELD_WEB_IMAGE')
    init_cmd.add_argument('--project', default='sysfield-match', help='Compose 项目名（缺省 sysfield-match）')
    init_cmd.add_argument('--admin-username', default='admin', help='首个管理员用户名（缺省 admin）')
    init_cmd.add_argument('--output', type=Path, default=REPO_ROOT / '.env', help='要创建的环境文件；必须不存在')
    init_cmd.set_defaults(func=cmd_init)
    raw = sub.add_parser('compose', help='用本实例的项目名与环境文件执行 docker compose（参数写在 -- 之后）')
    raw.add_argument('compose_args', nargs=argparse.REMAINDER)
    raw.set_defaults(func=lambda args: _run([sys.executable, str(REPO_ROOT / 'scripts/compose.py'), *args.compose_args]))
    precheck = sub.add_parser('upgrade-precheck', help='只读升级兼容预检；不写数据库、不改变运行资源')
    precheck.add_argument('precheck_args', nargs=argparse.REMAINDER)
    precheck.set_defaults(func=lambda args: _run([sys.executable, str(REPO_ROOT / 'scripts/upgrade_precheck.py'), *args.precheck_args]))

    auth = sub.add_parser('auth', help='创建受限 API service credential')
    auth_actions = auth.add_subparsers(dest='action', required=True)
    service = auth_actions.add_parser('create-service', help='创建一次性显示的 service token')
    service.add_argument('--service', default='e2e-runner', help='service subject（默认 e2e-runner）')
    service.add_argument('--name', default='sysfield E2E runner', help='凭据显示名')
    service.add_argument('--scopes', default='e2e:run,scenario:publish', help='逗号分隔的 scopes')
    service.add_argument('--days', type=positive_integer, choices=range(1, 30), default=29, help='有效天数（1-29）')
    service.add_argument('--api-url', default=lib.SYSFIELD_API_URL)
    service.add_argument('--output', help='写入 token 文件；不指定时只打印一次 token')
    service.add_argument('--force', action='store_true', help='允许覆盖已有 token 文件')
    service.set_defaults(func=cmd_create_service)
    wk = sub.add_parser('worker', help='登记与管理 worker：bundle/add/list/cordon/uncordon/retire/capacity/adopt/import（在控制面上）、init/preflight/up（在 worker 上）')
    wk_actions = wk.add_subparsers(dest='action', required=True)
    bundle = wk_actions.add_parser('bundle', help='在控制面上打包 worker 需要的文件与 release.json，复制到 worker 即可')
    bundle.add_argument('--output', type=Path, required=True, help='要创建的归档；必须不存在')
    bundle.add_argument('--control-url', required=True, help='worker 访问控制面 gateway 的管理地址，如 http://10.0.0.1:39882')
    bundle.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env', help='读取 SYSFIELD_IMAGE 等的控制面环境文件')
    bundle.add_argument('--image', help='覆盖 SYSFIELD_IMAGE')
    bundle.add_argument('--sysbox-image', help='覆盖 SYSBOX_IMAGE')
    bundle.add_argument('--tetragon-image', help='覆盖 SYSFIELD_TETRAGON_IMAGE')
    bundle.set_defaults(func=cmd_worker)
    init = wk_actions.add_parser('init', help='在 worker 主机上生成秘密、worker.env 和 join 文件')
    init.add_argument('name', help='worker 名，必须等于它的 SYSBOX_AGENT_ID')
    init.add_argument('--advertise', required=True, help='控制面访问本机的管理地址')
    init.add_argument('--endpoint', help='参赛者访问数据面的地址（缺省同 --advertise）')
    init.add_argument('--sysbox-image', help='缺省取 release.json')
    init.add_argument('--image', help='后端发布镜像 SYSFIELD_IMAGE，与控制面相同；缺省取 release.json')
    init.add_argument('--tetragon-image', help='固定版本观测源镜像；缺省取 release.json')
    init.add_argument('--obs-volume-id', help='本机观测盘的卷标识（观测默认开启，除非 --no-observe）')
    init.add_argument('--no-observe', action='store_true', help='不运行观测服务（SLA 探测仍然运行）')
    init.add_argument('--control-url', help='控制面 gateway 的管理地址，如 http://10.0.0.1:39882；缺省取 release.json')
    init.add_argument('--data-dir', default='/var/lib/sysfield-worker')
    init.add_argument('--project')
    init.add_argument('--env-out', type=Path, default=Path('worker.env'))
    init.add_argument('--join-out', type=Path, default=Path('worker.join.json'))
    init.set_defaults(func=cmd_worker)
    up = wk_actions.add_parser('up', help='在 worker 主机上一步启动：检查、准备、启动 Sysbox、注册身份、启动其余服务')
    up.add_argument('--project')
    up.add_argument('--env-file', type=Path, default=Path('worker.env'), help='worker init 生成的 worker.env（缺省当前目录）')
    up.add_argument('--no-pull', action='store_true', help='只在镜像已存在时启动；不自动拉取')
    up.set_defaults(func=cmd_worker)
    pre = wk_actions.add_parser('preflight', help='在 worker 主机上只读体检：Docker、Compose、时间同步、镜像、与 release.json 是否一致')
    pre.add_argument('--project')
    pre.add_argument('--env-file', type=Path, default=Path('worker.env'), help='worker init 生成的 worker.env（缺省当前目录）')
    pre.add_argument('--no-pull', action='store_true', help='按“不自动拉取”检查：缺镜像视为失败')
    pre.set_defaults(func=cmd_worker)
    for action, description in (('add', '登记一台 worker（读 join 文件，先探测可达性）'), ('list', '列出已登记的 worker'),
                                ('cordon', '不再向该 worker 放新环境'), ('uncordon', '恢复放置'),
                                ('retire', '永久退役一台已 cordon 且已清空的 worker（仅数据库模式）'),
                                ('capacity', '设置该 worker 的环境数上限，0 表示只由 worker 自己准入'),
                                ('adopt', '把 .env 里手写的四个 worker 变量收进 workers.json'),
                ('import', '把四个 worker 变量导入数据库（此后数据库是唯一来源，改动对运行中的服务生效）')):
        item = wk_actions.add_parser(action, help=description)
        item.add_argument('--project')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        item.add_argument('--workers-file', type=Path, help='缺省 <数据根>/workers.json')
        item.set_defaults(func=cmd_worker)
        if action == 'add':
            item.add_argument('--from', dest='join_file', required=True, help='worker init 生成的 join 文件；- 表示从标准输入读（如 ssh worker cat worker.join.json | ./sysfield worker add --from -）')
            item.add_argument('--no-probe', action='store_true', help='不探测 worker 是否可达')
            item.add_argument('--admin', help='已批准的管理员；数据库模式下必填')
            item.add_argument('--scenarios', action='append', type=Path, help='赛题目录（可重复；缺省 campaigns/scenarios 的 prod 与 test）；数据库模式下用来把赛题回填到新 worker')
        if action in ('cordon', 'uncordon', 'retire', 'capacity'):
            item.add_argument('name')
        if action == 'capacity':
            item.add_argument('value', type=int)
        if action == 'adopt':
            item.add_argument('--dry-run', action='store_true')
        if action in ('import', 'list', 'cordon', 'uncordon', 'retire', 'capacity'):
            item.add_argument('--admin', help='已批准的管理员（邮箱或用户 ID）；数据库模式下的改动记在其名下')
        if action == 'retire':
            item.add_argument('--carry-residue', action='store_true', help='带残留退役：只放过已确认残留的世代，不会标记为已解决')
        if action in ('cordon', 'uncordon', 'retire', 'capacity'):
            item.add_argument('--reason', help='原因（数据库模式下必填，随改动保存）')


    det = sub.add_parser('detector', help='每场比赛一套检测与评分服务：up、publish、down、status')
    det_actions = det.add_subparsers(dest='action', required=True)
    for action, description in (('up', '签发凭据并以预览模式启动'), ('publish', '确认后切到发布模式'),
                                ('down', '停止这一套服务'), ('status', '查看容器和评分报告')):
        item = det_actions.add_parser(action, help=description)
        item.add_argument('campaign', help='比赛 ID')
        item.add_argument('--project')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        item.add_argument('--root', type=Path, help='这一套服务的目录（缺省 <数据根>/detector/<比赛>）')
        item.set_defaults(func=cmd_detector)
        if action == 'up':
            item.add_argument('--admin', required=True, help='已批准的管理员（邮箱或用户 ID），凭据以其名义签发')
            item.add_argument('--image', help='检测镜像（缺省 $DETECTOR_IMAGE 或 sysfield-detector:local）')
            item.add_argument('--platform-url', help='容器访问平台 API 的地址')
            item.add_argument('--gateway-url', help='容器访问 gateway 的地址')
            item.add_argument('--days', type=positive_integer, default=30, help='凭据有效天数（1-30）')
            item.add_argument('--scorer-interval', type=positive_integer, default=300, help='评分间隔秒数')
            item.add_argument('--build', action='store_true', help='先从仓库构建检测镜像')
            item.add_argument('--dry-run', action='store_true', help='只显示将做的事，不改任何东西')
        if action == 'publish':
            item.add_argument('--confirm', help='再输入一次比赛 ID 以确认发布')
        if action == 'down':
            item.add_argument('--purge-state', action='store_true', help='同时删除状态卷')
    check = sub.add_parser('doctor', help='只读体检：配置、密钥强度、磁盘、worker 可达性、检测服务和容器状态')
    check.add_argument('--project')
    check.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
    check.add_argument('--no-containers', action='store_true', help='不检查容器状态')
    check.set_defaults(func=cmd_doctor)
    reset = sub.add_parser('reset', help='归档本实例比赛并等待资源释放；保留成绩和记录')
    reset.add_argument('--api-url', help='已登录的网页入口；服务端必须报告匹配实例身份')
    reset.add_argument('--project')
    reset.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
    reset.add_argument('--timeout', type=positive_integer, default=900)
    reset.set_defaults(func=cmd_script, script='cleanup.py')

    # These hand every remaining argument to another tool, including options argparse would claim for itself.
    for prefix, script in PASSTHROUGH.items():
        if tuple(sys.argv[1:1 + len(prefix)]) == prefix:
            try:
                _run([sys.executable, str(REPO_ROOT / 'scripts' / script), *sys.argv[1 + len(prefix):]])
            except subprocess.CalledProcessError as error:
                raise SystemExit(error.returncode) from error
            return
    args = parser.parse_args()
    if args.cmd is None:
        parser.print_help()
        return
    try:
        args.func(args)
    except subprocess.CalledProcessError as error:
        _show_captured(error)
        raise SystemExit(error.returncode) from error
    except (OSError, ValueError) as error:
        parser.exit(1, f'{error}\n')
    except KeyboardInterrupt:
        raise SystemExit(130) from None


if __name__ == '__main__':
    main()
