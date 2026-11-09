#!/usr/bin/env python3
"""Read-only, instance-scoped runtime journal and provider recovery diagnosis."""
from __future__ import annotations

import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

from compose import compose_argv
from instance import resolve_instance

MAX_BYTES = 1 << 20
IDENTIFIER = re.compile(r'[A-Za-z0-9:_-]{1,128}\Z')
TOPOLOGY = re.compile(r'cf-[A-Za-z0-9_-]{1,253}\Z')
STATUSES = {'pending', 'submitted', 'running', 'destroyed', 'deleting', 'succeeded',
            'failed', 'apply_failed', 'resupply', 'handed_off', 'blocked'}
INTENTS = {'apply', 'destroy', 'suspend', 'archive', 'rebuild'}
FIELDS = ('id', 'assignment_id', 'generation', 'version', 'intent', 'status',
          'topology', 'operation_key', 'external_ref', 'apply_deadline')


class Unknown(Exception):
    """The available evidence is insufficient; messages contain no source payload."""


def identifier(value):
    if not isinstance(value, str) or not IDENTIFIER.fullmatch(value):
        raise ValueError('invalid identifier')
    return value


def journal_query(limit, after=''):
    if type(limit) is not int or not 1 <= limit <= 100:
        raise ValueError('limit must be 1 through 100')
    predicate = f" AND id > '{identifier(after)}'" if after else ''
    columns = ', '.join(FIELDS)
    return f"""BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '5s';
WITH unresolved AS (
 SELECT {columns} FROM assignment_runtime_operations
 WHERE status NOT IN ('succeeded','handed_off')
), page AS (SELECT * FROM unresolved WHERE true{predicate} ORDER BY id LIMIT {limit + 1})
SELECT json_build_object('total', (SELECT count(*) FROM unresolved),
 'operations', COALESCE((SELECT json_agg(page ORDER BY id) FROM page), '[]'::json));
COMMIT;"""


def bounded_command(argv, *, env, timeout=7):
    # Files avoid unbounded communicate() allocations; suppress all raw stderr.
    with tempfile.TemporaryFile() as output:
        proc = subprocess.Popen(argv, stdout=output, stderr=subprocess.DEVNULL, env=env)
        deadline = time.monotonic() + timeout
        try:
            while proc.poll() is None:
                if time.monotonic() >= deadline or os.fstat(output.fileno()).st_size > MAX_BYTES:
                    raise Unknown('database read exceeded time or output budget')
                time.sleep(0.02)
            if proc.returncode or os.fstat(output.fileno()).st_size > MAX_BYTES:
                raise Unknown('database read failed')
            output.seek(0)
            return output.read(MAX_BYTES + 1).decode('utf-8')
        finally:
            if proc.poll() is None:
                proc.kill()
            proc.wait()


def validate_operation(raw):
    if not isinstance(raw, dict) or any(key not in raw for key in FIELDS):
        raise Unknown('incomplete journal record')
    try:
        for name in ('id', 'assignment_id', 'operation_key'):
            identifier(raw[name])
        if raw['external_ref'] is not None:
            identifier(raw['external_ref'])
        if not isinstance(raw['topology'], str) or not TOPOLOGY.fullmatch(raw['topology']):
            raise ValueError()
        if raw['intent'] not in INTENTS or raw['status'] not in STATUSES:
            raise ValueError()
        for name in ('version', 'generation'):
            if type(raw[name]) is not int or raw[name] < (1 if name == 'version' else 0):
                raise ValueError()
        if raw['apply_deadline'] is not None:
            parse_time(raw['apply_deadline'])
    except (ValueError, TypeError):
        raise Unknown('invalid journal record') from None
    return {key: raw[key] for key in FIELDS}


def read_journal(instance, limit, after):
    command = compose_argv(instance, args=('exec', '-T', 'postgres', 'sh', '-c',
                                           'exec psql -X -qAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"',
                                           'sh', journal_query(limit, after)))
    try:
        raw = json.loads(bounded_command(command, env=instance.environment()))
        if (not isinstance(raw, dict) or type(raw.get('total')) is not int or raw['total'] < 0
                or not isinstance(raw.get('operations'), list) or len(raw['operations']) > limit + 1):
            raise ValueError()
        if not after and len(raw['operations']) != min(raw['total'], limit + 1):
            raise ValueError()
        rows = [validate_operation(row) for row in raw['operations']]
        ids = [row['id'] for row in rows]
        if ids != sorted(set(ids)) or any(row <= after for row in ids) or len(rows) > raw['total']:
            raise ValueError()
        return {'total': raw['total'], 'operations': rows[:limit],
                'has_more': len(rows) > limit, 'next_after': ids[limit - 1] if len(rows) > limit else None}
    except (ValueError, TypeError, UnicodeError):
        raise Unknown('invalid database response') from None


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise Unknown('provider redirect refused')


@contextmanager
def request_deadline(seconds):
    """Linux CLI main-thread wall-clock bound, including DNS and trickled headers."""
    def expired(_signum, _frame):
        raise Unknown('provider total deadline exceeded')
    old_handler = signal.getsignal(signal.SIGALRM)
    old_timer = signal.getitimer(signal.ITIMER_REAL)
    if old_timer[0] > 0:
        raise Unknown('another process timer prevents bounded diagnosis')
    signal.signal(signal.SIGALRM, expired)
    signal.setitimer(signal.ITIMER_REAL, max(0.001, seconds))
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, old_handler)


class Provider:
    def __init__(self, url, token_file=None):
        parsed = urllib.parse.urlsplit(url)
        if (parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username
                or parsed.password or parsed.query or parsed.fragment or parsed.path not in ('', '/')):
            raise ValueError('Sysbox URL must be an explicit HTTP(S) origin without credentials')
        self.url = url.rstrip('/')
        self.opener = urllib.request.build_opener(NoRedirect(), urllib.request.ProxyHandler({}))
        self.token = ''
        if token_file:
            with token_file.open('r') as stream:
                self.token = stream.read(16385).strip()
            if len(self.token) > 16384 or '\n' in self.token or '\r' in self.token:
                raise ValueError('invalid token file')

    def get(self, path, timeout=5):
        request = urllib.request.Request(self.url + path, method='GET')
        if self.token:
            request.add_header('Authorization', 'Bearer ' + self.token)
        try:
            with request_deadline(timeout), self.opener.open(request, timeout=timeout) as response:
                if response.status != 200:
                    raise Unknown('provider did not return authoritative data')
                data = response.read(MAX_BYTES + 1)
                if len(data) > MAX_BYTES:
                    raise Unknown('provider response exceeds budget')
                result = json.loads(data)
                if not isinstance(result, dict):
                    raise Unknown('invalid provider document')
                return result
        except (OSError, ValueError, urllib.error.URLError):
            raise Unknown('provider read unavailable or malformed (404 is not empty inventory)') from None


def validate_run(op, raw):
    if not isinstance(raw, dict):
        raise Unknown('invalid run document')
    kind = 'apply' if op['intent'] == 'apply' else 'destroy'
    for key, expected in [('id', op['external_ref']), ('topology', op['topology']),
                          ('operation_key', op['operation_key']), ('op', kind)]:
        if raw.get(key) != expected:
            raise Unknown('provider receipt identity mismatch')
    if raw.get('operation', kind) != kind:
        raise Unknown('provider operation identity mismatch')
    if raw.get('status') not in ('queued', 'assigned', 'running', 'done', 'failed', 'cancelled'):
        raise Unknown('unknown provider run status')
    if type(raw.get('inputs_required', False)) is not bool:
        raise Unknown('invalid provider input recovery status')
    return {'status': raw['status'], 'inputs_required': raw.get('inputs_required', False)}


def validate_inventory(raw):
    if (not isinstance(raw, dict) or not isinstance(raw.get('resources'), list)
            or not isinstance(raw.get('active_operations'), list)
            or type(raw.get('state_exists')) is not bool or type(raw.get('metadata_exists')) is not bool):
        raise Unknown('incomplete cleanup inspection')
    return {'resource_count': len(raw['resources']), 'active_operation_count': len(raw['active_operations']),
            'state_exists': raw['state_exists'], 'metadata_exists': raw['metadata_exists']}


def parse_time(value):
    if not isinstance(value, str) or len(value) > 128:
        raise ValueError('invalid deadline')
    parsed = datetime.fromisoformat(value.replace('Z', '+00:00'))
    if parsed.tzinfo is None:
        raise ValueError('deadline lacks timezone')
    return parsed


def classify(op, run, inventory):
    if op['status'] == 'blocked':
        kind, action = 'blocked', 'Human inspection required; preserve journal ownership and inspect provider/agent health. Do not retry guest commands.'
    elif run and run['status'] in ('failed', 'cancelled'):
        kind = 'confirmed_failed'
        action = ('After human inspection, use admin POST /v1/assignments/{assignment_id}/reset for a new business intent; let the controller clean the old generation. Do not replay guest commands.'
                  if op['intent'] == 'apply' else
                  'Inspect remaining resources and restore provider health; allow the controller to reconcile the same cleanup operation. Do not delete metadata manually.')
    elif not op['external_ref']:
        kind, action = 'uncertain_admission', 'Restore controller/provider connectivity and allow reconciliation with the same key and payload; never create a replacement run or delete the journal.'
    elif op['apply_deadline'] and parse_time(op['apply_deadline']) < datetime.now(timezone.utc) and (not run or run['status'] != 'done'):
        kind, action = 'expired_unconfirmed', 'Deadline expiry does not prove resource release; inspect provider/agent health, do not retry guest commands or change generation.'
    elif run and run['inputs_required']:
        kind, action = 'inputs_required', 'Restore the fixed agent-connected API endpoint and controller; let the controller resupply the original inputs with the same key.'
    elif run and run['status'] == 'done' and op['intent'] != 'apply':
        kind, action = 'cleanup_confirmation', 'Allow controller cleanup only after authoritative empty inventory and no active operations; these sequential reads do not authorize manual deletion.'
    else:
        kind, action = 'in_progress', 'Monitor controller and agent progress; keep journal ownership unchanged. This snapshot is not permission to retry.'
    return {'classification': kind, 'recommendation': action}


def diagnose(instance, provider, limit=10, after='', *, journal_reader=read_journal):
    first = journal_reader(instance, limit, after)
    result = {'project': instance.project, 'total_unresolved': first['total'],
              'has_more': first['has_more'], 'next_after': first['next_after'],
              'operations': [], 'unknown': False, 'snapshot_consistent': False}
    deadline = time.monotonic() + 30
    for op in first['operations']:
        record = dict(op)
        try:
            if time.monotonic() >= deadline:
                raise Unknown('diagnostic time budget exhausted')
            run = None
            if op['external_ref']:
                run = validate_run(op, provider.get('/v1/runs/' + op['external_ref'], timeout=min(5, deadline - time.monotonic())))
            if time.monotonic() >= deadline:
                raise Unknown('diagnostic time budget exhausted')
            inventory = validate_inventory(provider.get('/v1/topologies/' + op['topology'] + '/cleanup-inspection', timeout=min(5, deadline - time.monotonic())))
            record.update(run=run, inventory=inventory, **classify(op, run, inventory))
        except Unknown as error:
            result['unknown'] = True
            record.update(classification='unknown', recommendation='Human inspection required; retain journal and resources.', reason=str(error))
        result['operations'].append(record)
    second = journal_reader(instance, limit, after)
    result['snapshot_consistent'] = first == second
    if first != second:
        result['unknown'] = True
        for record in result['operations']:
            record.update(classification='changed_during_inspection', recommendation='Controller state changed during inspection; repeat read-only diagnosis before taking any action.')
    return result


def write_evidence(path, report):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as stream:
        json.dump(report, stream, indent=2)
        stream.write('\n')
        stream.flush()
        os.fsync(stream.fileno())


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project', required=True)
    parser.add_argument('--env-file', required=True, type=Path)
    parser.add_argument('--sysbox-url', required=True, help='Explicit agent-connected Sysbox API origin')
    parser.add_argument('--sysbox-token-file', type=Path)
    parser.add_argument('--limit', type=int, default=10)
    parser.add_argument('--after', default='', help='Previous next_after cursor; bounded keyset pagination')
    parser.add_argument('--evidence', type=Path, help='Create new private evidence file; never overwrite')
    args = parser.parse_args(argv)
    try:
        journal_query(args.limit, args.after)
        instance = resolve_instance(project=args.project, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
        report = diagnose(instance, Provider(args.sysbox_url, args.sysbox_token_file), args.limit, args.after)
        if args.evidence:
            write_evidence(args.evidence, report)
        print(json.dumps(report, indent=2))
        return 2 if report['unknown'] or report['has_more'] or args.after else 0
    except (Unknown, ValueError, OSError, UnicodeError):
        # Exception payloads may contain environment paths, command output or HTTP bodies.
        print(json.dumps({'unknown': True, 'reason': 'Read-only diagnosis failed; verify explicit instance, connectivity and evidence destination.'}))
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
