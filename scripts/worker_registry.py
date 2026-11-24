"""Control-plane side of `sysfield worker add | list | cordon | uncordon | capacity | adopt`.

The control plane reads four environment variables, each keyed by worker name, and refuses to start if any
registered Sysbox does not answer. This module keeps one file, `workers.json`, as the source of truth and
renders those four variables into a marked block of the instance environment file, so the same fact is never
copied by hand into four places. Nothing here restarts a service: a changed registry takes effect when `api`
and `gateway` are recreated, which an operator decides and times.
"""
from __future__ import annotations

import json
import os
import shutil
import socket
import time
from pathlib import Path
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

import worker_join

SCHEMA = 1
BEGIN = '# >>> sysfield workers (managed by `./sysfield worker`; edit workers.json, not this block) >>>'
END = '# <<< sysfield workers <<<'
VARIABLES = ('SYSFIELD_SYSBOX_WORKERS_JSON', 'SYSFIELD_GATEWAYS_JSON', 'SYSFIELD_OBSERVATION_WORKERS_JSON',
             'SYSFIELD_SUBNET_INVENTORY_URLS')
Registry = dict  # {"schema": 1, "workers": {name: entry}}


def empty() -> Registry:
    return {'schema': SCHEMA, 'workers': {}}


def load(path: Path) -> Registry:
    if not path.exists():
        return empty()
    data = json.loads(path.read_text(encoding='utf-8'))
    if data.get('schema') != SCHEMA or not isinstance(data.get('workers'), dict):
        raise ValueError(f'{path} is not a worker registry (schema {SCHEMA})')
    return data


def save(path: Path, registry: Registry) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_name('.' + path.name + '.tmp')
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, 'w', encoding='utf-8') as handle:
        handle.write(json.dumps(registry, indent=2, sort_keys=True) + '\n')
    os.chmod(temp, 0o600)
    os.replace(temp, path)


def validate_join(record: dict) -> dict:
    """Check the shape of a join record; never echo its values (they are tokens)."""
    if record.get('schema') != worker_join.SCHEMA:
        raise ValueError('unsupported join record schema')
    name = worker_join.validate_name(str(record.get('name', '')))
    for section, keys in (('sysbox', ('url', 'token')), ('gateway', ('id', 'url', 'control_token'))):
        body = record.get(section)
        if not isinstance(body, dict) or any(not isinstance(body.get(k), str) or not body[k] for k in keys):
            raise ValueError(f'join record: {section} needs {", ".join(keys)}')
    if 'observation' in record:
        body = record['observation']
        if not isinstance(body, dict) or any(not isinstance(body.get(k), str) or not body[k] for k in ('url', 'token')):
            raise ValueError('join record: observation needs url and token')
    if 'sla' in record:
        body = record['sla']
        if not isinstance(body, dict) or set(body) != {'blackbox_url'} or not isinstance(body['blackbox_url'], str):
            raise ValueError('join record: sla needs exactly blackbox_url')
        parts = urlsplit(body['blackbox_url'])
        if parts.scheme not in ('http', 'https') or not parts.hostname or parts.username or parts.path not in ('', '/') or parts.query or parts.fragment:
            raise ValueError('join record: sla blackbox_url must be a plain http(s) origin')
    if not isinstance(record.get('inventory_url'), str) or not record['inventory_url']:
        raise ValueError('join record: inventory_url is required')
    for url in (record['sysbox']['url'], record['gateway']['url'], record['inventory_url'],
                *([record['observation']['url']] if 'observation' in record else [])):
        parts = urlsplit(url)
        if parts.scheme not in ('http', 'https') or not parts.hostname or parts.username:
            raise ValueError('join record: every url must be a plain http(s) address')
    for token in (record['sysbox']['token'], record['gateway']['control_token'],
                  *([record['observation']['token']] if 'observation' in record else [])):
        if any(ch.isspace() for ch in token):
            raise ValueError('join record: tokens must not contain whitespace')
    record['name'] = name
    return record


def entry_from_join(record: dict) -> dict:
    entry = {'sysbox': dict(record['sysbox']), 'gateway': dict(record['gateway']),
             'inventory_url': record['inventory_url'], 'capacity': 0, 'cordoned': False}
    if 'observation' in record:
        entry['observation'] = dict(record['observation'])
    return entry


def add(registry: Registry, record: dict) -> Registry:
    record = validate_join(record)
    name = record['name']
    workers = registry['workers']
    if name in workers:
        raise ValueError(f'worker {name} is already registered; a worker is never re-registered under live environments')
    for other, entry in workers.items():
        if entry['sysbox']['url'].rstrip('/') == record['sysbox']['url'].rstrip('/'):
            raise ValueError(f'{record["sysbox"]["url"]} is already registered as {other}')
    workers[name] = entry_from_join(record)
    return registry


def set_cordon(registry: Registry, name: str, cordoned: bool) -> Registry:
    entry(registry, name)['cordoned'] = cordoned
    return registry


def set_capacity(registry: Registry, name: str, capacity: int) -> Registry:
    if type(capacity) is not int or capacity < 0:
        raise ValueError('capacity must be a non-negative integer (0 leaves admission to the worker)')
    entry(registry, name)['capacity'] = capacity
    return registry


def entry(registry: Registry, name: str) -> dict:
    try:
        return registry['workers'][name]
    except KeyError:
        raise ValueError(f'worker {name} is not registered (known: {", ".join(sorted(registry["workers"])) or "none"})') from None


def render(registry: Registry) -> dict[str, str]:
    """The four variables the control plane reads, byte-for-byte what an operator would otherwise type."""
    workers = registry['workers']
    sysbox, gateways, observation, inventory = {}, {}, {}, []
    for name in sorted(workers):
        w = workers[name]
        sysbox[name] = {'url': w['sysbox']['url'], 'token': w['sysbox']['token'],
                        **({'capacity': w['capacity']} if w.get('capacity') else {}),
                        **({'cordoned': True} if w.get('cordoned') else {})}
        gateways[name] = {'id': w['gateway']['id'], 'url': w['gateway']['url'], 'control_token': w['gateway']['control_token']}
        if 'observation' in w:
            observation[name] = {'url': w['observation']['url'], 'token': w['observation']['token']}
        inventory.append(w['inventory_url'])
    compact = {'separators': (',', ':'), 'ensure_ascii': False}
    values = {'SYSFIELD_SYSBOX_WORKERS_JSON': json.dumps(sysbox, **compact),
              'SYSFIELD_GATEWAYS_JSON': json.dumps(gateways, **compact),
              'SYSFIELD_SUBNET_INVENTORY_URLS': json.dumps(inventory, **compact)}
    if observation:
        values['SYSFIELD_OBSERVATION_WORKERS_JSON'] = json.dumps(observation, **compact)
    return values


def managed_block(registry: Registry) -> str:
    return BEGIN + '\n' + ''.join(f'{k}={v}\n' for k, v in sorted(render(registry).items())) + END + '\n'


def defined_outside_block(text: str) -> list[str]:
    inside, found = False, []
    for line in text.splitlines():
        if line.startswith(BEGIN):
            inside = True
        elif line.startswith(END):
            inside = False
        elif not inside:
            key = line.strip().removeprefix('export ').partition('=')[0].strip()
            if key in VARIABLES and not line.lstrip().startswith('#'):
                found.append(key)
    return found


def apply_block(text: str, registry: Registry) -> str:
    """Replace the managed block, or append it. Refuses to leave a second definition of a variable."""
    clash = defined_outside_block(text)
    if clash:
        raise ValueError(f'the environment file already sets {", ".join(sorted(set(clash)))} by hand; '
                         'run `./sysfield worker adopt` to move them into workers.json first')
    block = managed_block(registry)
    if BEGIN in text and END in text:
        start = text.index(BEGIN)
        stop = text.index(END, start) + len(END)
        stop += 1 if text[stop:stop + 1] == '\n' else 0
        return text[:start] + block + text[stop:]
    return text.rstrip('\n') + ('\n\n' if text.strip() else '') + block


def write_env(env_path: Path, registry: Registry, *, backup: bool = True, base_text: str | None = None) -> Path | None:
    """Rewrite the managed block in one atomic replace. `base_text` stands in for the file's content (adopt
    passes the content with the hand-written variables already removed)."""
    original = base_text if base_text is not None else (env_path.read_text(encoding='utf-8') if env_path.exists() else '')
    updated = apply_block(original, registry)
    saved = None
    if backup and env_path.exists():
        saved = env_path.with_name(f'{env_path.name}.bak-{time.strftime("%Y%m%dT%H%M%S")}')
        shutil.copy2(env_path, saved)
    temp = env_path.with_name('.' + env_path.name + '.tmp')
    mode = env_path.stat().st_mode & 0o777 if env_path.exists() else 0o600
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, mode)
    with os.fdopen(fd, 'w', encoding='utf-8') as handle:
        handle.write(updated)
    os.chmod(temp, mode)
    os.replace(temp, env_path)
    return saved


# ── adopt: turn the four hand-written variables into a registry without changing what the control plane reads ──

def parse_env_values(text: str) -> dict[str, str]:
    found = {}
    for line in text.splitlines():
        stripped = line.strip().removeprefix('export ')
        key, sep, value = stripped.partition('=')
        key = key.strip()
        if sep and key in VARIABLES and not line.lstrip().startswith('#'):
            value = value.strip()
            if len(value) >= 2 and value[0] == value[-1] and value[0] in '\'"':
                value = value[1:-1]
            found[key] = value
    return found


def host(url: str) -> str:
    return (urlsplit(url).hostname or '').lower()


def from_variables(values: dict[str, str]) -> Registry:
    if 'SYSFIELD_SYSBOX_WORKERS_JSON' not in values:
        raise ValueError('SYSFIELD_SYSBOX_WORKERS_JSON is not set; there is nothing to adopt')
    sysbox = json.loads(values['SYSFIELD_SYSBOX_WORKERS_JSON'])
    gateways = json.loads(values.get('SYSFIELD_GATEWAYS_JSON') or '{}')
    observation = json.loads(values.get('SYSFIELD_OBSERVATION_WORKERS_JSON') or '{}')
    inventory = json.loads(values.get('SYSFIELD_SUBNET_INVENTORY_URLS') or '[]')
    if set(gateways) - set(sysbox) or set(observation) - set(sysbox):
        raise ValueError('a gateway or observation entry has no matching worker; the keys must be the same worker names')
    by_host = {}
    for url in inventory:
        by_host.setdefault(host(url), []).append(url)
    registry = empty()
    for name, body in sorted(sysbox.items()):
        if name not in gateways:
            raise ValueError(f'worker {name} has no gateway entry; adopt needs every field to reproduce the registry exactly')
        urls = by_host.get(host(body['url']), [])
        if len(urls) != 1:
            raise ValueError(f'cannot tell which subnet inventory belongs to {name} '
                             f'(found {len(urls)} on its host); add it with `worker add` instead')
        item = {'sysbox': {'url': body['url'], 'token': body['token']},
                'gateway': {'id': gateways[name]['id'], 'url': gateways[name]['url'],
                            'control_token': gateways[name]['control_token']},
                'inventory_url': urls[0], 'capacity': int(body.get('capacity', 0)), 'cordoned': bool(body.get('cordoned', False))}
        if name in observation:
            item['observation'] = {'url': observation[name]['url'], 'token': observation[name]['token']}
        registry['workers'][name] = item
    unmatched = [u for us in by_host.values() for u in us if u not in {w['inventory_url'] for w in registry['workers'].values()}]
    if unmatched:
        raise ValueError('a subnet inventory url does not belong to any worker')
    return registry


def same_meaning(values: dict[str, str], registry: Registry) -> bool:
    """Adoption must be a no-op: the registry has to render to the same data the variables held."""
    rendered = render(registry)
    for key in VARIABLES:
        old, new = values.get(key), rendered.get(key)
        if (old is None) != (new is None):
            if old in (None, '', '{}', '[]') and new in (None, '', '{}', '[]'):
                continue
            return False
        if old is not None and json.loads(old) != json.loads(new):
            return False
    return True


def strip_variables(text: str) -> str:
    return ''.join(line for line in text.splitlines(keepends=True)
                   if line.strip().removeprefix('export ').partition('=')[0].strip() not in VARIABLES or line.lstrip().startswith('#'))


# ── probing: a bad entry would stop the control plane from starting, so look before registering ──

def probe(entry_: dict, name: str, *, timeout: float = 5.0) -> list[str]:
    """Problems found reaching one worker from here; empty means it answered as expected."""
    problems = []
    try:
        request = Request(entry_['sysbox']['url'].rstrip('/') + '/v1/agents',
                          headers={'Authorization': 'Bearer ' + entry_['sysbox']['token']})
        with urlopen(request, timeout=timeout) as response:
            body = json.load(response)
        agents = body if isinstance(body, list) else body.get('agents', [])
        if [a.get('id') for a in agents] != [name]:
            problems.append(f'its Sysbox lists agents {[a.get("id") for a in agents]}, expected only [{name!r}]: '
                            'the worker name must equal SYSBOX_AGENT_ID')
    except OSError as error:
        problems.append(f'its Sysbox API did not answer: {type(error).__name__}')
    except ValueError:
        problems.append('its Sysbox API returned something that is not JSON')
    for label, url in (('access gateway', entry_['gateway']['url']),
                       *((('observation reader', entry_['observation']['url']),) if 'observation' in entry_ else ()),
                       *((('service probe (blackbox)', entry_['blackbox_url']),) if entry_.get('blackbox_url') else ())):
        parts = urlsplit(url)
        try:
            with socket.create_connection((parts.hostname, parts.port or (443 if parts.scheme == 'https' else 80)), timeout=timeout):
                pass
        except OSError as error:
            problems.append(f'its {label} is not reachable: {type(error).__name__}')
    try:
        with urlopen(entry_['inventory_url'], timeout=timeout):
            pass
    except OSError as error:
        problems.append(f'its subnet inventory did not answer: {type(error).__name__}')
    return problems
