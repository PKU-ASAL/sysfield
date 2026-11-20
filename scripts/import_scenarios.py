#!/usr/bin/env python3
"""发布赛题 bundle，不创建比赛或启动参赛环境。"""
from __future__ import annotations

import argparse
from pathlib import Path

import lib


def active_template(name: str) -> str:
    try:
        path = lib.scenario_dir(name)
    except ValueError as error:
        raise argparse.ArgumentTypeError(str(error)) from error
    if path.parent != lib.SCENARIOS_ROOT / 'prod':
        raise argparse.ArgumentTypeError(
            f"{name} 不在 prod/，不能作为正式比赛模板；使用 scenario templates 查看当前模板"
        )
    return name


def add_import_arguments(parser: argparse.ArgumentParser) -> None:
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument('-s', '--template', type=active_template, help='当前仓库模板短名（scenario templates 查看）')
    source.add_argument('--dir', type=Path, help='赛题 bundle 文件夹（包含 sysbox/）')
    source.add_argument('--all', action='store_true', help='导入 prod/ 下全部已验收赛题')
    parser.add_argument('--api-url', default=lib.SYSFIELD_API_URL, help='平台 API 地址（默认读取 SYSFIELD_API_URL）')
    parser.add_argument('--dry-run', action='store_true', help='仅检查文件并预览，不调用 API')


def list_templates() -> None:
    for name, path in lib.scenario_index().items():
        if path.parent == lib.SCENARIOS_ROOT / 'prod':
            print(f'{name:26} {path.relative_to(lib.REPO_ROOT)}')


def run_import(args: argparse.Namespace) -> None:
    if args.dir is not None:
        sources = [(str(args.dir), args.dir.expanduser())]
        if lib.ARCHIVE_TIER in args.dir.expanduser().resolve().parts:
            print('[已退役] 显式导入归档场景，仅供复现；制品交付未验收，不推荐用于新比赛。', flush=True)
    elif args.all:
        prod = lib.SCENARIOS_ROOT / 'prod'
        # Every prod entry must be a readable bundle; a broken or missing
        # directory is an error rather than something to skip silently.
        sources = [(path.name, path) for path in sorted(prod.iterdir())
                   if not path.name.startswith('.')]
    else:
        sources = [(args.template, lib.scenario_dir(args.template))]
    # Validate the entire batch before publishing any item.
    bundles = [(name, lib.read_scenario_bundle(path)) for name, path in sources]
    completed = 0
    for name, files in bundles:
        if args.dry_run:
            print(f'[检查] {name}: {len(files)} 个文件', flush=True)
            continue
        try:
            revision = lib.publish_scenario_files(args.api_url, files)
        except (SystemExit, OSError, ValueError) as error:
            raise SystemExit(f'导入失败：{name}；已完成 {completed}/{len(bundles)}。可重跑，相同内容幂等。\n{error}') from error
        completed += 1
        print(f'[导入] {name}: {revision}', flush=True)
    if not args.dry_run:
        print(f'已导入 {completed} 个赛题；刷新建赛页面即可选择。', flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_import_arguments(parser)
    try:
        run_import(parser.parse_args())
    except (ValueError, OSError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
