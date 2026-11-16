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
import import_scenarios
import lib
from instance import resolve_instance

OPERATIONS = {
    'up': '首次启动全栈（包含依赖）',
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
    if getattr(args, 'issuer_public_key', None):
        command += ['--issuer-public-key', str(args.issuer_public_key.expanduser().resolve())]
    if action == 'trust-worker':
        command += ['--agent-id', args.agent_id, '--host-public-key', str(args.host_public_key.expanduser().resolve())]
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
                                ('trust-worker', '导入一个已声明 worker 的宿主公钥，不替换已有公钥')]:
        item = sysbox_actions.add_parser(action, help=description)
        item.add_argument('--project', help='Compose 项目名（默认读取环境文件中的实例配置）')
        item.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
        if action == 'enroll':
            item.add_argument('--identity', type=Path,
                              help='显式指定本实例此前注册的身份文件；不会轮换身份')
        if action == 'prepare':
            item.add_argument('--issuer-public-key', type=Path,
                              help='仅 worker 宿主：控制面的 issuer 公钥（32 字节 Ed25519）')
        if action == 'trust-worker':
            item.add_argument('--agent-id', required=True, help='SYSBOX_WORKER_AGENT_IDS 中声明的 worker Agent ID')
            item.add_argument('--host-public-key', type=Path, required=True,
                              help='在该 worker 上生成的 32 字节 Ed25519 公钥文件')
        item.set_defaults(func=cmd_sysbox)
    bootstrap = sysbox_actions.add_parser('bootstrap', help='首次启动：准备、注册 Sysbox 身份并启动全栈')
    bootstrap.add_argument('--project', help='Compose 项目名（默认读取环境文件中的实例配置）')
    bootstrap.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
    bootstrap.add_argument('--no-pull', action='store_true', help='只在镜像已存在时启动；不自动拉取')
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
    reset = sub.add_parser('reset', help='归档本实例比赛并等待资源释放；保留成绩和记录')
    reset.add_argument('--api-url', help='已登录的网页入口；服务端必须报告匹配实例身份')
    reset.add_argument('--project')
    reset.add_argument('--env-file', type=Path, default=REPO_ROOT / '.env')
    reset.add_argument('--timeout', type=positive_integer, default=900)
    reset.set_defaults(func=cmd_script, script='cleanup.py')

    args = parser.parse_args()
    if args.cmd is None:
        parser.print_help()
        return
    try:
        args.func(args)
    except subprocess.CalledProcessError as error:
        raise SystemExit(error.returncode) from error
    except (OSError, ValueError) as error:
        parser.exit(1, f'{error}\n')
    except KeyboardInterrupt:
        raise SystemExit(130) from None


if __name__ == '__main__':
    main()
