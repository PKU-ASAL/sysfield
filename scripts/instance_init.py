"""`sysfield init`: write a control plane's `.env` from `.env.example` with generated secrets and the few values that
only the operator knows. Nothing is started and an existing file is never replaced."""
from __future__ import annotations

import os
import re
import secrets
from pathlib import Path

MIN_PASSWORD = 16
HEX_SECRETS = ('SYSFIELD_MASTER_KEY', 'SYSFIELD_WG_PRIVATE_KEY', 'SYSFIELD_WG_CONTROL_TOKEN')
PASSWORDS = ('SYSBOX_POSTGRES_PASSWORD', 'SYSFIELD_POSTGRES_PASSWORD', 'GRAFANA_ADMIN_PASSWORD')
MODES = ('single', 'control')
PROJECT = re.compile(r'[a-z0-9][a-z0-9_-]{0,62}')


def generate_hex() -> str:
    return secrets.token_hex(32)


def build_env(template: str, *, mode: str, project: str, data_dir: str, origin: str, image: str, web_image: str,
              admin_username: str = 'admin', generate=generate_hex) -> tuple[str, str]:
    """Return the new file text and the generated admin password. `template` is `.env.example`: every comment and
    default stays, only the lines named here are set, so the file reads like the example the operator knows."""
    if mode not in MODES:
        raise ValueError(f'mode must be one of {MODES}')
    if not PROJECT.fullmatch(project):
        raise ValueError('project must be lowercase letters, digits, - or _')
    if not Path(data_dir).is_absolute():
        raise ValueError('--data-dir must be an absolute path')
    if not origin.startswith(('http://', 'https://')) or origin.endswith('/'):
        raise ValueError('--origin must be an http(s) URL without a trailing slash, e.g. https://match.example.edu')
    if not image or not web_image:
        raise ValueError('--image and --web-image are required: the release images of the backend and the web entrance')
    admin_password = generate()[:32]
    values = {'COMPOSE_PROJECT_NAME': project, 'SYSFIELD_DATA_DIR': data_dir, 'SYSFIELD_AUTH_ORIGIN': origin,
              'SYSFIELD_IMAGE': image, 'SYSFIELD_WEB_IMAGE': web_image}
    values.update({key: generate() for key in HEX_SECRETS})
    values.update({key: generate()[:32] for key in PASSWORDS})
    if mode == 'control':
        # A control plane runs no Sysbox of its own; workers join afterwards with `worker add`.
        values['PROFILES'] = ''
    activated = {'LOCAL_ADMIN_USERNAME': admin_username, 'LOCAL_ADMIN_PASSWORD': admin_password}
    if mode == 'control':
        activated['SYSFIELD_WORKER_REGISTRY'] = 'database'
    seen, out = set(), []
    for line in template.splitlines():
        key, sep, _ = line.partition('=')
        bare = key.lstrip('# ').strip()
        if sep and key in values:
            line, seen = f'{key}={values[key]}', seen | {key}
        elif sep and key.startswith('#') and bare in activated and bare not in seen:
            line, seen = f'{bare}={activated[bare]}', seen | {bare}
        out.append(line)
    missing = (set(values) | set(activated)) - seen
    if missing:
        raise ValueError(f'.env.example has no line for {sorted(missing)}; update scripts/instance_init.py')
    return '\n'.join(out) + '\n', admin_password


def write_new(path: Path, text: str) -> None:
    """Create the file with mode 0600; refuse to replace an existing one."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w', encoding='utf-8') as handle:
        handle.write(text)
