#!/usr/bin/env python3
"""发布赛题 bundle，不创建比赛或启动参赛环境。"""
from __future__ import annotations

import argparse
from pathlib import Path

import lib


def active_template(name: str) -> str:
    try:
        lib.scenario_dir(name)
    except ValueError as error:
        raise argparse.ArgumentTypeError(str(error)) from error
    if name not in lib.SCENARIOS:
        raise argparse.ArgumentTypeError(f"未知模板 {name}；使用 scenario templates 查看当前模板")
    return name


def add_import_arguments(parser: argparse.ArgumentParser) -> None:
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument('-s', '--template', type=active_template, help='当前仓库模板短名（scenario templates 查看）')
    source.add_argument('--dir', type=Path, help='赛题 bundle 文件夹（包含 sysbox/）')
    source.add_argument('--all', action='store_true', help='导入全部当前内置模板，不含 archive 目录')
    parser.add_argument('--api-url', default=lib.CYBERFIELD_API_URL, help='平台 API 地址（默认读取 CYBERFIELD_API_URL）')
    parser.add_argument('--dry-run', action='store_true', help='仅检查文件并预览，不调用 API')


def list_templates() -> None:
    for name, directory in lib.SCENARIOS.items():
        print(f'{name:26} campaigns/scenarios/{directory}')


def run_import(args: argparse.Namespace) -> None:
    if args.dir is not None:
        sources = [(str(args.dir), args.dir.expanduser())]
        if args.dir.expanduser().resolve().name.startswith('archive-'):
            print('[已退役] 显式导入归档场景，仅供复现；制品交付未验收，不推荐用于新比赛。', flush=True)
    else:
        names = lib.SCENARIOS if args.all else [args.template]
        sources = [(name, lib.scenario_dir(name)) for name in names]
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
