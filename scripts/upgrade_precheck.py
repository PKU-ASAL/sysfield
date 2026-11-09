#!/usr/bin/env python3
"""Read-only upgrade compatibility precheck for one sysfield instance.

This extends the existing instance resolver and read-only runtime journal
diagnosis. It never opens a write transaction, never starts or stops a service
and never creates a second journal. It binds a verdict to the instance, the
target declaration and one evidence snapshot; the report is not a long-term
upgrade licence.

Two evidence classes are kept separate:

* capabilities actually reported by the current endpoint;
* capabilities declared by the target release, validated by the Go contract
  test over services/match/api/sysbox-runtime-compat.v1.json.

Old endpoint results are never used to prove that the target supports a
capability. Missing target evidence is reported as unknown, not compatible.
"""
from __future__ import annotations

import argparse
from collections import Counter
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import parse_qs, unquote, urlsplit

from compose import compose_argv, run
from instance import ROOT, resolve_instance
from runtime_recovery import (Unknown, bounded_command, classify, validate_inventory,
                              validate_run, write_evidence)
from runtime_recovery import Provider, read_journal
from state_migration import verify_manifest

REPORT_VERSION = 'sysfield.upgrade-precheck.v1'
RULES_PATH = ROOT / 'services/match/api/sysbox-runtime-compat.v1.json'
MIGRATIONS = ROOT / 'services/match/migrations'
IMMUTABLE_IMAGE = re.compile(r'(?:sha256:[0-9a-f]{64}|[A-Za-z0-9][A-Za-z0-9._:/@-]*@sha256:[0-9a-f]{64})\Z')
MIGRATION_NAME = re.compile(r'[0-9]{3}_[a-z0-9_]+\.sql\Z')
HEX_DIGEST = re.compile(r'[0-9a-f]{64}\Z')
UNFINISHED_KEYS = ('in_progress', 'uncertain_admission', 'inputs_required',
                  'cleanup_confirmation', 'expired_unconfirmed', 'confirmed_failed')
CORE_UNFINISHED_KEYS = ('in_progress', 'uncertain_admission', 'inputs_required', 'cleanup_confirmation')
OPAQUE_CATEGORIES = ('blocked', 'unknown')

SCHEMA_QUERY = """BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '5s';
SELECT json_build_object(
 'has_migrations', to_regclass('public.schema_migrations') IS NOT NULL,
 'has_users', to_regclass('public.users') IS NOT NULL,
 'rows', CASE WHEN to_regclass('public.schema_migrations') IS NULL THEN '[]'::json
   ELSE (SELECT COALESCE(json_agg(json_build_object('name', name, 'checksum', checksum) ORDER BY name), '[]'::json)
         FROM public.schema_migrations) END);
COMMIT;"""


class Check(Exception):
    """A stable, non-secret reason category for one failed check."""

    def __init__(self, reason: str):
        super().__init__(reason)
        self.reason = reason


def digest(value) -> str:
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(',', ':')).encode()).hexdigest()


def utc_now() -> datetime:
    return datetime.now(timezone.utc)


def load_rules(path: Path = RULES_PATH) -> dict:
    try:
        raw = json.loads(path.read_text())
    except (OSError, ValueError):
        raise Check('compat_rules_unavailable') from None
    required = raw.get('required_capabilities')
    if (raw.get('format_version') != 1 or not isinstance(raw.get('protocols'), list)
            or not raw['protocols'] or not all(isinstance(item, str) for item in raw['protocols'])
            or not isinstance(required, dict) or not required
            or not isinstance(raw.get('blocking_checks'), list)
            or raw.get('target_declaration_schema') != 'sysfield.sysbox-target-declaration.v1'):
        raise Check('compat_rules_invalid')
    for value in required.values():
        if type(value) not in (bool, int):
            raise Check('compat_rules_invalid')
    return raw


def _bool_map(value, required) -> dict:
    if not isinstance(value, dict) or any(type(value.get(key)) is not bool for key in required):
        raise Check('target_declaration_invalid')
    for key, item in value.items():
        if key in UNFINISHED_KEYS and type(item) is not bool:
            raise Check('target_declaration_invalid')
    return {key: value.get(key, False) for key in UNFINISHED_KEYS}


def load_declaration(path: Path, rules: dict) -> dict:
    try:
        data = path.read_bytes()
        raw = json.loads(data)
    except (OSError, ValueError):
        raise Check('target_declaration_unreadable') from None
    if (not isinstance(raw, dict) or raw.get('declaration_version') != rules['target_declaration_schema']
            or not isinstance(raw.get('release'), str) or not raw['release'] or len(raw['release']) > 128
            or not isinstance(raw.get('protocol'), str) or not raw['protocol']
            or not isinstance(raw.get('capabilities'), dict)
            or not isinstance(raw.get('images'), dict)
            or set(raw['images']) != {'api', 'host_supervisor', 'agent'}
            or not all(isinstance(value, str) and IMMUTABLE_IMAGE.fullmatch(value)
                       for value in raw['images'].values())):
        raise Check('target_declaration_invalid')
    capabilities = raw['capabilities']
    if 'protocol' in capabilities:
        raise Check('target_declaration_invalid')
    for key, expected in rules['required_capabilities'].items():
        if key not in capabilities or type(capabilities[key]) is not type(expected):
            raise Check('target_declaration_invalid')
    unfinished = _bool_map(raw.get('unfinished_operations'), CORE_UNFINISHED_KEYS)
    receipts = raw.get('legacy_cleanup_receipts')
    if not isinstance(receipts, dict) or type(receipts.get('compatible')) is not bool:
        raise Check('target_declaration_invalid')
    recovery = raw.get('recovery')
    if not isinstance(recovery, dict) or type(recovery.get('backup_restore_compatible')) is not bool:
        raise Check('target_declaration_invalid')
    return {'release': raw['release'], 'protocol': raw['protocol'], 'capabilities': capabilities,
            'images': raw['images'], 'unfinished_operations': unfinished,
            'legacy_cleanup_receipts': {'compatible': receipts['compatible']},
            'recovery': {'backup_restore_compatible': recovery['backup_restore_compatible']},
            'declaration_sha256': hashlib.sha256(data).hexdigest()}


def capability_status(capabilities, rules: dict) -> dict:
    missing, mismatched = [], []
    for key, expected in rules['required_capabilities'].items():
        if not isinstance(capabilities, dict) or key not in capabilities:
            missing.append(key)
        elif capabilities[key] != expected or type(capabilities[key]) is not type(expected):
            mismatched.append(key)
    protocol = capabilities.get('protocol') if isinstance(capabilities, dict) else None
    if protocol not in rules['protocols']:
        missing.append('protocol')
    return {'status': 'pass' if not missing and not mismatched else 'fail',
            'protocol': protocol if isinstance(protocol, str) else None,
            'missing': missing, 'mismatched': mismatched}


def read_current_capabilities(provider) -> dict:
    raw = provider.get('/v1/capabilities')
    if not isinstance(raw, dict):
        raise Unknown('invalid capability document')
    if not isinstance(raw.get('protocol'), str):
        raise Unknown('capability protocol missing')
    return raw


def image_digest(value) -> str | None:
    if not isinstance(value, str):
        return None
    if value.startswith('sha256:') and HEX_DIGEST.fullmatch(value[7:]):
        return value
    if '@sha256:' in value:
        suffix = value.rsplit('@sha256:', 1)[1]
        return 'sha256:' + suffix if HEX_DIGEST.fullmatch(suffix) else None
    return None


def evaluate_images(configured_image, declaration: dict | None, observed: dict | None) -> dict:
    if declaration is None:
        return {'status': 'unknown', 'reason': 'target_declaration_missing'}
    declared = declaration['images']
    if len(set(declared.values())) != 1:
        return {'status': 'fail', 'reason': 'execution_images_inconsistent'}
    observed = observed or {}
    unresolved, mismatched = [], []
    for name, configured in (('api', configured_image), ('host_supervisor', configured_image),
                             ('agent', configured_image)):
        value = observed.get(name, configured)
        actual = image_digest(value)
        if actual is None:
            unresolved.append(name)
        elif actual != declared[name]:
            mismatched.append(name)
    if mismatched:
        return {'status': 'fail', 'reason': 'execution_image_mismatch', 'services': mismatched}
    if unresolved:
        return {'status': 'unknown', 'reason': 'execution_image_unverified', 'services': unresolved}
    return {'status': 'pass', 'reason': None, 'image': declared['api']}


def _environment(value) -> dict[str, str]:
    if isinstance(value, dict):
        return {str(key): str(item) for key, item in value.items() if item is not None}
    if isinstance(value, list):
        return dict(item.split('=', 1) for item in value if isinstance(item, str) and '=' in item)
    return {}


def evaluate_instance(instance, config: dict | None) -> dict:
    if not isinstance(config, dict):
        return {'status': 'unknown', 'reason': 'instance_config_unreadable'}
    try:
        services = config['services']
        api = services['sysbox-api']
        database = services['sysbox-postgres']
        if config.get('name') and config['name'] != instance.project:
            return {'status': 'fail', 'reason': 'project_mismatch'}
        sources = []
        for volume in api.get('volumes') or []:
            if isinstance(volume, dict) and volume.get('target') == '/var/lib/sysbox':
                sources.append(Path(volume.get('source', '')).resolve())
        expected = (instance.data_root / 'sysbox').resolve()
        if len(sources) != 1 or sources[0] != expected:
            return {'status': 'fail', 'reason': 'sysbox_home_mount_mismatch'}
        backend = _environment(api.get('environment')).get('SYSBOX_STATE_BACKEND', '')
        database_env = _environment(database.get('environment'))
        parsed = urlsplit(backend)
        if (parsed.scheme not in ('postgres', 'postgresql') or parsed.hostname not in ('sysbox-postgres', '127.0.0.1', 'localhost')
                or not parsed.password or not database_env.get('POSTGRES_PASSWORD')):
            return {'status': 'unknown', 'reason': 'database_ownership_unverified'}
        if (unquote(parsed.username or '') != database_env.get('POSTGRES_USER')
                or unquote(parsed.password or '') != database_env.get('POSTGRES_PASSWORD')
                or unquote(parsed.path.lstrip('/')) != database_env.get('POSTGRES_DB')):
            return {'status': 'fail', 'reason': 'database_ownership_mismatch'}
        if set(parse_qs(parsed.query, keep_blank_values=True)) - {'sslmode', 'topology', 'application_name', 'connect_timeout'}:
            return {'status': 'fail', 'reason': 'database_ownership_query_mismatch'}
        return {'status': 'pass', 'reason': None, 'project': instance.project, 'data_root': str(instance.data_root)}
    except (KeyError, TypeError, ValueError, AttributeError):
        return {'status': 'unknown', 'reason': 'instance_config_incomplete'}


def read_compose_config(instance) -> dict:
    result = run(instance, 'config', '--format', 'json', capture_output=True)
    value = json.loads(result.stdout)
    if not isinstance(value, dict):
        raise Unknown('invalid compose configuration')
    return value


def read_schema(instance, *, runner=None) -> dict:
    runner = runner or bounded_command
    command = compose_argv(instance, args=(
        'exec', '-T', 'postgres', 'sh', '-c',
        'exec psql -X -qAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"',
        'sh', SCHEMA_QUERY))
    try:
        raw = json.loads(runner(command, env=instance.environment()))
    except (ValueError, TypeError, UnicodeError):
        raise Unknown('invalid schema response') from None
    if (not isinstance(raw, dict) or type(raw.get('has_migrations')) is not bool
            or type(raw.get('has_users')) is not bool or not isinstance(raw.get('rows'), list)):
        raise Unknown('invalid schema response')
    rows = []
    for row in raw['rows']:
        if (not isinstance(row, dict) or not isinstance(row.get('name'), str)
                or not MIGRATION_NAME.fullmatch(row['name'])
                or not isinstance(row.get('checksum'), str) or not HEX_DIGEST.fullmatch(row['checksum'])):
            raise Unknown('invalid schema response')
        rows.append({'name': row['name'], 'checksum': row['checksum']})
    if [row['name'] for row in rows] != sorted({row['name'] for row in rows}):
        raise Unknown('invalid schema response')
    return {'has_migrations': raw['has_migrations'], 'has_users': raw['has_users'], 'rows': rows}


def local_migrations(root: Path = MIGRATIONS) -> dict[str, str]:
    result = {}
    for path in sorted(root.glob('*.sql')):
        result[path.name] = hashlib.sha256(path.read_bytes()).hexdigest()
    if '001_init.sql' not in result:
        raise Unknown('local migration baseline missing')
    return result


def evaluate_schema(observed: dict | None, local: dict[str, str]) -> dict:
    if observed is None:
        return {'status': 'unknown', 'reason': 'schema_evidence_missing'}
    if observed['has_users'] and not observed['has_migrations']:
        return {'status': 'fail', 'reason': 'untracked_schema'}
    applied = {row['name']: row['checksum'] for row in observed['rows']}
    unknown = sorted(set(applied) - set(local))
    mismatched = sorted(name for name, checksum in applied.items() if name in local and local[name] != checksum)
    pending = sorted(set(local) - set(applied))
    if unknown:
        return {'status': 'fail', 'reason': 'schema_unrecognized_by_target',
                'unrecognized': unknown[:20], 'applied_count': len(applied), 'pending_count': len(pending)}
    if mismatched:
        return {'status': 'fail', 'reason': 'migration_checksum_mismatch',
                'mismatched': mismatched[:20], 'applied_count': len(applied), 'pending_count': len(pending)}
    return {'status': 'pass', 'reason': None, 'applied_count': len(applied),
            'pending_count': len(pending), 'pending': pending[:20]}


def collect_journal(instance, *, limit: int = 50, max_pages: int = 20, reader=None) -> dict:
    reader = reader or read_journal
    if not 1 <= limit <= 100 or not 1 <= max_pages <= 200:
        raise ValueError('journal bounds must be positive and bounded')
    after = ''
    operations, seen = [], set()
    total = None
    for page_number in range(1, max_pages + 1):
        page = reader(instance, limit, after)
        if total is None:
            total = page['total']
        elif page['total'] != total:
            raise Unknown('journal total changed during inspection')
        for operation in page['operations']:
            if operation['id'] in seen:
                raise Unknown('duplicate journal record')
            seen.add(operation['id'])
            operations.append(operation)
        if not page['has_more']:
            if len(operations) != total:
                raise Unknown('incomplete journal pagination')
            return {'operations': operations, 'total': total, 'pagination_complete': True,
                    'pages': page_number}
        if not page['next_after']:
            raise Unknown('journal cursor missing')
        after = page['next_after']
    return {'operations': operations, 'total': total if total is not None else len(operations),
            'pagination_complete': False, 'pages': max_pages, 'reason': 'page_budget_exhausted'}


def evaluate_operations(collected: dict | None, provider, declaration: dict | None,
                        rules: dict, *, deadline_seconds: float = 30) -> dict:
    if collected is None:
        return {'status': 'unknown', 'reason': 'journal_evidence_missing',
                'pagination_complete': False, 'summary': {}, 'unsupported': [],
                'legacy_receipts': {'status': 'unknown', 'reason': 'journal_evidence_missing', 'destroy_count': 0}}
    operations = collected['operations']
    summary = Counter()
    unsupported = []
    deadline = time.monotonic() + deadline_seconds
    try:
        for operation in operations:
            if time.monotonic() >= deadline:
                summary['unknown'] += 1
                continue
            run_document = None
            try:
                if operation['external_ref']:
                    run_document = validate_run(operation, provider.get(
                        '/v1/runs/' + operation['external_ref'], timeout=min(5, max(0.1, deadline - time.monotonic()))))
                inventory = validate_inventory(provider.get(
                    '/v1/topologies/' + operation['topology'] + '/cleanup-inspection',
                    timeout=min(5, max(0.1, deadline - time.monotonic()))))
                summary[classify(operation, run_document, inventory)['classification']] += 1
            except Unknown:
                summary['unknown'] += 1
    except (AttributeError, KeyError, TypeError, ValueError):
        summary['unknown'] += 1
    destroy_count = sum(1 for operation in operations if operation['intent'] != 'apply')
    if declaration is None:
        operations_status = {'status': 'unknown', 'reason': 'target_declaration_missing'}
        receipt_status = {'status': 'unknown', 'reason': 'target_declaration_missing', 'destroy_count': destroy_count}
    else:
        support = declaration['unfinished_operations']
        for category, count in summary.items():
            if category in OPAQUE_CATEGORIES:
                unsupported.append(category)
            elif not support.get(category, False):
                unsupported.append(category)
        operations_status = ({'status': 'fail', 'reason': 'unfinished_operation_unsupported',
                              'categories': sorted(set(unsupported))}
                             if unsupported else {'status': 'pass', 'reason': None})
        if destroy_count and not declaration['legacy_cleanup_receipts']['compatible']:
            receipt_status = {'status': 'fail', 'reason': 'legacy_cleanup_receipt_missing',
                              'destroy_count': destroy_count}
        else:
            receipt_status = {'status': 'pass', 'reason': None, 'destroy_count': destroy_count}
    if not collected['pagination_complete']:
        operations_status = {'status': 'unknown', 'reason': collected.get('reason', 'pagination_incomplete')}
    return {'status': operations_status['status'], 'reason': operations_status['reason'],
            'pagination_complete': collected['pagination_complete'],
            'summary': {'total_unresolved': collected['total'], 'by_classification': dict(sorted(summary.items())),
                        'by_intent': dict(sorted(Counter(operation['intent'] for operation in operations).items())),
                        'pages': collected['pages']},
            'unsupported': sorted(set(unsupported)),
            'legacy_receipts': receipt_status}


def evaluate_recovery(backup: Path | None, declaration: dict | None, *, verifier=verify_manifest) -> dict:
    if declaration is None:
        return {'status': 'unknown', 'reason': 'target_declaration_missing', 'backup_manifest': 'unknown'}
    claim = declaration['recovery']['backup_restore_compatible']
    if not backup:
        return {'status': 'unknown', 'reason': 'recovery_evidence_missing', 'backup_manifest': 'missing'}
    try:
        verifier(backup)
        manifest = 'verified'
    except (OSError, ValueError, KeyError, TypeError, json.JSONDecodeError):
        return {'status': 'fail', 'reason': 'recovery_backup_manifest_invalid', 'backup_manifest': 'invalid'}
    if not claim:
        return {'status': 'fail', 'reason': 'target_recovery_claim_missing', 'backup_manifest': manifest}
    return {'status': 'pass', 'reason': None, 'backup_manifest': manifest}


def repository_commit(root: Path = ROOT) -> str | None:
    try:
        result = subprocess.run(['git', '-C', str(root), 'rev-parse', 'HEAD'],
                                capture_output=True, text=True, timeout=5, check=False)
    except (OSError, subprocess.SubprocessError):
        return None
    value = result.stdout.strip()
    return value if result.returncode == 0 and re.fullmatch(r'[0-9a-f]{40,64}', value) else None


def build_report(*, instance, collected_at: datetime, max_age_seconds: int, target_path: Path | None,
                 target: dict | None, target_error: str | None, config: dict | None,
                 current: dict | None, current_error: str | None, schema: dict | None,
                 local: dict[str, str] | None, schema_error: str | None,
                 journal: dict | None, journal_error: str | None, operations: dict | None,
                 observed_images: dict | None, recovery: dict | None) -> dict:
    configured_image = None
    controller_image = None
    if isinstance(config, dict):
        services = config.get('services') or {}
        configured_image = (services.get('sysbox-api') or {}).get('image')
        controller_image = (services.get('api') or {}).get('image')

    rules = load_rules()
    checks = []
    instance_check = evaluate_instance(instance, config)
    checks.append({'name': 'instance_identity', **instance_check})

    image_check = evaluate_images(configured_image, target, observed_images)
    checks.append({'name': 'execution_images', **image_check})

    target_capabilities = capability_status(
        {**target['capabilities'], 'protocol': target['protocol']}, rules) if target else None
    current_capabilities = capability_status(current, rules) if current else None
    if target is None:
        protocol_check = {'status': 'unknown', 'reason': target_error or 'target_declaration_missing'}
    elif target_capabilities['status'] != 'pass':
        protocol_check = {'status': 'fail', 'reason': 'target_protocol_incompatible',
                          'missing': sorted(set(target_capabilities['missing'] + target_capabilities['mismatched']))}
    else:
        protocol_check = {'status': 'pass', 'reason': None}
    checks.append({'name': 'protocol', **protocol_check})

    if schema is None or local is None:
        schema_check = {'status': 'unknown', 'reason': schema_error or 'schema_evidence_missing'}
    else:
        schema_check = evaluate_schema(schema, local)
    checks.append({'name': 'database_schema', **schema_check})

    if operations is None or journal is None:
        operations_check = {'status': 'unknown', 'reason': journal_error or 'journal_evidence_missing'}
        receipts_check = {'status': 'unknown', 'reason': journal_error or 'journal_evidence_missing'}
    else:
        operations_check = {'status': operations['status'], 'reason': operations['reason'],
                            'categories': operations.get('unsupported', [])}
        receipts_check = dict(operations['legacy_receipts'], name='legacy_cleanup_receipts')
    checks.append({'name': 'unfinished_operations', **operations_check})
    if 'name' not in receipts_check:
        receipts_check = {'name': 'legacy_cleanup_receipts', **receipts_check}
    checks.append(receipts_check)

    recovery_check = recovery or {'status': 'unknown', 'reason': 'recovery_evidence_missing'}
    checks.append({'name': 'recovery_preparation', **recovery_check})

    order = {name: index for index, name in enumerate(rules['blocking_checks'])}
    checks.sort(key=lambda check: order.get(check['name'], len(order)))
    verdict = 'compatible'
    for check in checks:
        if check['status'] == 'fail':
            verdict = 'blocked'
            break
    if verdict == 'compatible' and any(check['status'] != 'pass' for check in checks):
        verdict = 'unknown'
    blocking = [f"{check['name']}:{check.get('reason')}" for check in checks if check['status'] != 'pass']

    snapshot_consistent = journal is not None and journal['pagination_complete'] and schema is not None
    target_digest = target['declaration_sha256'] if target else None
    snapshot = {
        'journal_sha256': digest(journal['operations']) if journal else None,
        'schema_sha256': digest(schema) if schema else None,
        'current_capabilities_sha256': digest(current) if current else None,
        'target_declaration_sha256': target_digest,
        'consistent': snapshot_consistent,
    }
    valid_until = collected_at + timedelta(seconds=max_age_seconds)
    return {
        'report_version': REPORT_VERSION,
        'verdict': verdict,
        'collected_at': collected_at.isoformat(),
        'valid_until': valid_until.isoformat(),
        'max_age_seconds': max_age_seconds,
        'instance': {'project': instance.project, 'data_root': str(instance.data_root),
                     'env_file': str(instance.env_file), 'api_url': instance.api_url},
        'current_version': {
            'repository_commit': repository_commit(),
            'controller_image': controller_image,
            'configured_image': configured_image,
            'observed_images': observed_images or {},
        },
        'target_version': {
            'declaration': str(target_path) if target_path else None,
            'status': 'valid' if target else ('invalid' if target_path else 'missing'),
            'reason': None if target else (target_error or 'target_declaration_missing'),
            'release': target['release'] if target else None,
            'protocol': target['protocol'] if target else None,
            'images': target['images'] if target else None,
            'declaration_sha256': target_digest,
        },
        'protocol': {
            'required_capabilities': rules['required_capabilities'],
            'accepted_protocols': rules['protocols'],
            'current': {'status': current_capabilities['status'] if current_capabilities else 'unknown',
                        'reason': None if current_capabilities else (current_error or 'current_capabilities_unavailable'),
                        'protocol': current_capabilities['protocol'] if current_capabilities else None},
            'target': {'status': target_capabilities['status'] if target_capabilities else 'unknown',
                       'protocol': target['protocol'] if target else None,
                       'missing': sorted(set(target_capabilities['missing'] + target_capabilities['mismatched'])) if target_capabilities else None},
        },
        'schema': {'status': schema_check['status'], 'reason': schema_check.get('reason'),
                   'applied_count': schema_check.get('applied_count'),
                   'pending_count': schema_check.get('pending_count')},
        'operations': operations or {'status': 'unknown', 'reason': journal_error or 'journal_evidence_missing',
                                     'pagination_complete': False, 'summary': {}},
        'recovery': recovery_check,
        'checks': checks,
        'blocking_reasons': blocking,
        'snapshot': snapshot,
        'binding': {'project': instance.project, 'data_root': str(instance.data_root),
                    'target_declaration_sha256': target_digest,
                    'collected_at': collected_at.isoformat(), 'valid_until': valid_until.isoformat()},
    }


def collect(instance, provider, *, target_path: Path | None = None, backup: Path | None = None,
            observed_images: dict | None = None, limit: int = 50, max_pages: int = 20,
            max_age_seconds: int = 300, now: datetime | None = None,
            compose_reader=None, schema_reader=None,
            journal_reader=None, verifier=None, local_reader=None) -> dict:
    compose_reader = compose_reader or read_compose_config
    schema_reader = schema_reader or read_schema
    journal_reader = journal_reader or read_journal
    verifier = verifier or verify_manifest
    local_reader = local_reader or local_migrations
    collected_at = now or utc_now()
    rules = load_rules()
    target, target_error = None, None
    if target_path:
        try:
            target = load_declaration(target_path, rules)
        except Check as error:
            target_error = error.reason

    config = None
    try:
        config = compose_reader(instance)
    except (Unknown, ValueError, OSError, TypeError, subprocess.SubprocessError):
        config = None

    current, current_error = None, None
    try:
        current = read_current_capabilities(provider)
    except Unknown as error:
        current_error = str(error) or 'current_capabilities_unavailable'
    except (OSError, ValueError, TypeError):
        current_error = 'current_capabilities_unavailable'

    schema, schema_error = None, None
    try:
        schema = schema_reader(instance)
    except Unknown as error:
        schema_error = str(error) or 'schema_evidence_unavailable'
    except (OSError, ValueError, TypeError, subprocess.SubprocessError):
        schema_error = 'schema_evidence_unavailable'

    local = None
    try:
        local = local_reader()
    except (Unknown, OSError):
        if schema_error is None:
            schema_error = 'local_migrations_unavailable'

    journal, journal_error = None, None
    try:
        journal = collect_journal(instance, limit=limit, max_pages=max_pages, reader=journal_reader)
    except Unknown as error:
        journal_error = str(error) or 'journal_evidence_unavailable'
    except (ValueError, TypeError, OSError):
        journal_error = 'journal_evidence_unavailable'

    operations = evaluate_operations(journal, provider, target, rules)
    recovery = evaluate_recovery(backup, target, verifier=verifier)

    # The report binds one snapshot. A second read proves the journal and schema
    # did not change while evidence was collected.
    if journal is not None and journal['pagination_complete']:
        try:
            second = collect_journal(instance, limit=limit, max_pages=max_pages, reader=journal_reader)
            if second['operations'] != journal['operations'] or second['total'] != journal['total']:
                journal_error = 'journal_changed_during_inspection'
                journal = None
        except (Unknown, ValueError, TypeError, OSError):
            journal_error = 'journal_changed_during_inspection'
            journal = None
    if schema is not None:
        try:
            if schema_reader(instance) != schema:
                schema_error = 'schema_changed_during_inspection'
                schema = None
        except (Unknown, ValueError, TypeError, OSError, subprocess.SubprocessError):
            schema_error = 'schema_changed_during_inspection'
            schema = None

    report = build_report(
        instance=instance, collected_at=collected_at, max_age_seconds=max_age_seconds,
        target_path=target_path, target=target, target_error=target_error, config=config,
        current=current, current_error=current_error, schema=schema, local=local,
        schema_error=schema_error, journal=journal, journal_error=journal_error,
        operations=operations, observed_images=observed_images, recovery=recovery)
    return report


def validate_evidence(report: dict, *, now: datetime | None = None, project: str | None = None,
                      target_declaration_sha256: str | None = None) -> dict:
    if not isinstance(report, dict) or report.get('report_version') != REPORT_VERSION:
        return {'valid': False, 'reason': 'unsupported_report'}
    try:
        valid_until = datetime.fromisoformat(report['valid_until'])
        collected_at = datetime.fromisoformat(report['collected_at'])
        if valid_until.tzinfo is None or collected_at.tzinfo is None:
            raise ValueError()
    except (KeyError, TypeError, ValueError):
        return {'valid': False, 'reason': 'invalid_report_timestamp'}
    current = now or utc_now()
    if current.tzinfo is None:
        current = current.replace(tzinfo=timezone.utc)
    if current > valid_until:
        return {'valid': False, 'reason': 'stale_snapshot'}
    if report.get('verdict') != 'compatible':
        return {'valid': False, 'reason': 'not_compatible'}
    snapshot = report.get('snapshot') or {}
    if snapshot.get('consistent') is not True:
        return {'valid': False, 'reason': 'inconsistent_snapshot'}
    binding = report.get('binding') or {}
    if project is not None and binding.get('project') != project:
        return {'valid': False, 'reason': 'instance_mismatch'}
    if (target_declaration_sha256 is not None
            and binding.get('target_declaration_sha256') != target_declaration_sha256):
        return {'valid': False, 'reason': 'target_mismatch'}
    return {'valid': True, 'reason': None}


def load_observed_images(path: Path | None) -> dict | None:
    if not path:
        return None
    try:
        raw = json.loads(path.read_text())
    except (OSError, ValueError):
        raise Check('observed_images_unreadable') from None
    if (not isinstance(raw, dict) or set(raw) - {'api', 'host_supervisor', 'agent'}
            or not all(isinstance(key, str) and isinstance(value, str) for key, value in raw.items())):
        raise Check('observed_images_invalid')
    return raw


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project', required=True)
    parser.add_argument('--env-file', required=True, type=Path)
    parser.add_argument('--sysbox-url', required=True, help='Explicit agent-connected Sysbox API origin')
    parser.add_argument('--sysbox-token-file', type=Path)
    parser.add_argument('--target-declaration', type=Path)
    parser.add_argument('--backup', type=Path)
    parser.add_argument('--observed-images', type=Path, help='Read-only projection of image digests')
    parser.add_argument('--limit', type=int, default=50)
    parser.add_argument('--max-pages', type=int, default=20)
    parser.add_argument('--max-age-seconds', type=int, default=300)
    parser.add_argument('--evidence', type=Path, help='Create a new private report; never overwrite')
    parser.add_argument('--verify-evidence', type=Path, help='Re-validate an existing report without collecting')
    parser.add_argument('--now', help='Explicit ISO-8601 clock for evidence re-validation')
    args = parser.parse_args(argv)
    try:
        if args.verify_evidence:
            report = json.loads(args.verify_evidence.read_text())
            now = datetime.fromisoformat(args.now.replace('Z', '+00:00')) if args.now else None
            result = validate_evidence(report, now=now)
            print(json.dumps(result))
            return 0 if result['valid'] else 2
        if not 1 <= args.limit <= 100 or not 1 <= args.max_pages <= 200 or args.max_age_seconds < 1:
            raise ValueError('bounded bounds are required')
        instance = resolve_instance(project=args.project, env_file=args.env_file,
                                    caller_cwd=Path.cwd(), environ=os.environ)
        report = collect(instance, Provider(args.sysbox_url, args.sysbox_token_file),
                         target_path=args.target_declaration, backup=args.backup,
                         observed_images=load_observed_images(args.observed_images),
                         limit=args.limit, max_pages=args.max_pages,
                         max_age_seconds=args.max_age_seconds)
        if args.evidence:
            write_evidence(args.evidence, report)
        print(json.dumps(report, indent=2))
        return {'compatible': 0, 'blocked': 1}.get(report['verdict'], 2)
    except Check as error:
        print(json.dumps({'report_version': REPORT_VERSION, 'verdict': 'unknown',
                          'blocking_reasons': [error.reason]}))
        return 2
    except (Unknown, ValueError, OSError, UnicodeError, subprocess.SubprocessError):
        # Exception payloads may contain paths, command output or HTTP bodies.
        print(json.dumps({'report_version': REPORT_VERSION, 'verdict': 'unknown',
                          'blocking_reasons': ['precheck_failed']}))
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
