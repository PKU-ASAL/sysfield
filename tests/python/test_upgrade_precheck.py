"""Read-only upgrade precheck: target evidence, blocking rules and snapshot binding.

Every test uses fixtures and controlled interfaces. No Docker, PostgreSQL or
network endpoint is contacted; the defaults under test are the same read-only
SQL and GET paths the deployed command uses.
"""
from __future__ import annotations

from datetime import datetime, timedelta, timezone
import json
from pathlib import Path
import sys

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
import upgrade_precheck as precheck
from runtime_recovery import Unknown

IMAGE = 'sha256:' + 'a' * 64
OTHER_IMAGE = 'sha256:' + 'b' * 64
NOW = datetime(2026, 11, 5, 12, 0, tzinfo=timezone.utc)


class FakeInstance:
    project = 'precheck-test'
    env_file = Path('/tmp/instance.env')
    api_url = 'http://127.0.0.1:39880'
    profiles = ()
    role = 'control'

    def __init__(self, root: Path):
        self.data_root = root

    def environment(self):
        return {}


def rules() -> dict:
    return precheck.load_rules()


def compose_config(instance, *, image=IMAGE, project=None, mount=None, backend=None, database=None):
    database = database or {'POSTGRES_USER': 'sysbox', 'POSTGRES_PASSWORD': 'fixture-db-password', 'POSTGRES_DB': 'sysbox'}
    backend = backend or ('postgres://sysbox:fixture-db-password@sysbox-postgres:5432/sysbox'
                          '?sslmode=disable&topology={topology}')
    return {
        'name': project or instance.project,
        'services': {
            'sysbox-api': {
                'image': image,
                'volumes': [{'type': 'bind', 'source': str(mount or (instance.data_root / 'sysbox')),
                             'target': '/var/lib/sysbox'}],
                'environment': {'SYSBOX_STATE_BACKEND': backend},
            },
            'sysbox-postgres': {'environment': database},
        },
    }


def declaration(**updates) -> dict:
    value = {
        'declaration_version': 'sysfield.sysbox-target-declaration.v1',
        'release': 'fixture-release',
        'protocol': 'sysbox-runtime-v1',
        'capabilities': dict(rules()['required_capabilities']),
        'images': {'api': IMAGE, 'host_supervisor': IMAGE, 'agent': IMAGE},
        'unfinished_operations': {'in_progress': True, 'uncertain_admission': True,
                                  'inputs_required': True, 'cleanup_confirmation': True},
        'legacy_cleanup_receipts': {'compatible': True, 'plan': 'fixture'},
        'recovery': {'backup_restore_compatible': True},
    }
    return value | updates


def write_declaration(tmp_path: Path, value: dict | None) -> Path:
    tmp_path.mkdir(parents=True, exist_ok=True)
    path = tmp_path / 'target.json'
    path.write_text(json.dumps(value if value is not None else declaration()))
    return path


def current_capabilities(**updates) -> dict:
    value = {'protocol': 'sysbox-runtime-v1', 'durable_apply': True, 'keyed_destroy': True,
             'cleanup_inspection': True, 'single_api_execution': True, 'claim_replay': True,
             'cleanup_receipt_protocol': 1, 'run_error_protocol': 1}
    value.update(updates)
    return value


def operation(**updates):
    value = dict(id='op-1', assignment_id='a-1', generation=1, version=2, intent='apply',
                 status='running', topology='cf-team-g1', operation_key='key:1',
                 external_ref='run-1', apply_deadline=None)
    value.update(updates)
    return value


def run_document(**updates):
    value = dict(id='run-1', topology='cf-team-g1', operation_key='key:1',
                 op='apply', status='running', inputs_required=False)
    value.update(updates)
    return value


def inventory(**updates):
    value = dict(resources=[], active_operations=[], state_exists=True, metadata_exists=True)
    value.update(updates)
    return value


class FakeProvider:
    def __init__(self, capabilities=None, runs=None, inventories=None):
        self.capabilities = capabilities if capabilities is not None else current_capabilities()
        self.runs = runs or {}
        self.inventories = inventories or {}
        self.paths = []

    def get(self, path, timeout=5):
        self.paths.append(path)
        if path == '/v1/capabilities':
            return self.capabilities
        for prefix, value in self.runs.items():
            if path == '/v1/runs/' + prefix:
                return value
        for topology, value in self.inventories.items():
            if path == '/v1/topologies/' + topology + '/cleanup-inspection':
                return value
        return inventory()


def page(operations=None, *, total=None, has_more=False, next_after=None):
    operations = operations or []
    return {'total': len(operations) if total is None else total, 'operations': operations,
            'has_more': has_more, 'next_after': next_after}


LOCAL = {'001_init.sql': 'c' * 64, '002_next.sql': 'd' * 64}


def schema_fixture(*, rows=None, has_migrations=True, has_users=True):
    rows = rows if rows is not None else [{'name': '001_init.sql', 'checksum': LOCAL['001_init.sql']}]
    return {'has_migrations': has_migrations, 'has_users': has_users, 'rows': rows}


def collect(tmp_path, *, target=None, provider=None, schema=None, journal=None, config=None,
            backup=None, observed=None, now=NOW, max_age=300, max_pages=20, reader=None,
            recovery=True):
    instance = FakeInstance(tmp_path)
    target_path = write_declaration(tmp_path, target if target is not None else declaration())
    if backup is None and recovery:
        backup = tmp_path / 'backup'
        backup.mkdir(exist_ok=True)
    return precheck.collect(
        instance, provider or FakeProvider(),
        target_path=None if target == 'missing' else target_path,
        backup=backup,
        observed_images=observed,
        max_age_seconds=max_age,
        now=now,
        max_pages=max_pages,
        compose_reader=lambda _instance: compose_config(instance) if config is None else config,
        schema_reader=lambda _instance: schema if schema is not None else schema_fixture(),
        journal_reader=reader or (lambda *_args: journal if journal is not None else page()),
        verifier=lambda _path: {'version': 1},
        local_reader=lambda: dict(LOCAL),
    )


def check(report, name):
    return next(item for item in report['checks'] if item['name'] == name)


def test_rules_are_structured_versioned_and_match_openapi():
    loaded = rules()
    contract = yaml.safe_load((ROOT / 'services/match/api/sysbox.v1.yaml').read_text())
    schema = contract['paths']['/v1/capabilities']['get']['responses']['200']['content']['application/json']['schema']
    assert set(schema['properties']) - {'protocol'} == set(loaded['required_capabilities'])
    assert set(schema['required']) - {'protocol'} == set(loaded['required_capabilities'])
    assert set(schema['properties']['protocol']['enum']) == set(loaded['protocols'])
    declared = contract['info']['x-runtime-compat-rules']
    assert declared == 'sysbox-runtime-compat.v1.json'
    assert (ROOT / 'services/match/api' / declared).is_file()
    assert loaded['blocking_checks'] == [
        'instance_identity', 'execution_images', 'protocol', 'database_schema',
        'unfinished_operations', 'legacy_cleanup_receipts', 'recovery_preparation']


def test_old_current_endpoint_never_proves_target_capabilities(tmp_path):
    old = FakeProvider(current_capabilities(cleanup_receipt_protocol=0, claim_replay=False))
    report = collect(tmp_path, provider=old)
    assert check(report, 'protocol')['status'] == 'pass'
    assert report['protocol']['current']['status'] == 'fail'
    assert report['verdict'] == 'compatible'

    missing = collect(tmp_path / 'missing', target='missing')
    assert missing['verdict'] == 'unknown'
    assert check(missing, 'protocol')['status'] == 'unknown'
    assert missing['protocol']['current']['status'] == 'pass'


def test_target_missing_required_capability_blocks(tmp_path):
    value = declaration(capabilities=dict(rules()['required_capabilities'], claim_replay=False))
    report = collect(tmp_path, target=value)
    assert report['verdict'] == 'blocked'
    assert check(report, 'protocol')['status'] == 'fail'
    assert 'claim_replay' in check(report, 'protocol')['missing']


def test_target_protocol_must_be_accepted(tmp_path):
    value = declaration(protocol='future-runtime-v9')
    report = collect(tmp_path, target=value)
    assert report['verdict'] == 'blocked'
    assert check(report, 'protocol')['reason'] == 'target_protocol_incompatible'


@pytest.mark.parametrize('configured,observed,status,verdict', [
    (IMAGE, None, 'pass', 'compatible'),
    (IMAGE, {'api': IMAGE, 'host_supervisor': IMAGE, 'agent': IMAGE}, 'pass', 'compatible'),
    ('sysbox:runtime-release', None, 'unknown', 'unknown'),
    ('sysbox:runtime-release', {'api': IMAGE, 'host_supervisor': IMAGE, 'agent': IMAGE}, 'pass', 'compatible'),
    (OTHER_IMAGE, None, 'fail', 'blocked'),
])
def test_execution_image_identity_combinations(tmp_path, configured, observed, status, verdict):
    instance = FakeInstance(tmp_path)
    report = collect(tmp_path, config=compose_config(instance, image=configured), observed=observed)
    assert check(report, 'execution_images')['status'] == status
    assert report['verdict'] == verdict


def test_declared_components_must_share_one_immutable_image(tmp_path):
    value = declaration(images={'api': IMAGE, 'host_supervisor': IMAGE, 'agent': OTHER_IMAGE})
    report = collect(tmp_path, target=value)
    assert check(report, 'execution_images')['status'] == 'fail'
    assert report['verdict'] == 'blocked'


def test_instance_identity_mismatch_blocks(tmp_path):
    instance = FakeInstance(tmp_path)
    report = collect(tmp_path, config=compose_config(instance, project='other-project'))
    assert check(report, 'instance_identity')['status'] == 'fail'
    assert report['verdict'] == 'blocked'

    wrong_mount = collect(tmp_path / 'mount', config=compose_config(instance, mount=tmp_path / 'other'))
    assert check(wrong_mount, 'instance_identity')['reason'] == 'sysbox_home_mount_mismatch'


def test_schema_checksum_and_unrecognized_migration_block(tmp_path):
    mismatch = collect(tmp_path, schema=schema_fixture(rows=[{'name': '001_init.sql', 'checksum': 'e' * 64}]))
    assert check(mismatch, 'database_schema')['reason'] == 'migration_checksum_mismatch'
    assert mismatch['verdict'] == 'blocked'

    unknown = collect(tmp_path, schema=schema_fixture(rows=[
        {'name': '001_init.sql', 'checksum': LOCAL['001_init.sql']},
        {'name': '099_future.sql', 'checksum': 'f' * 64}]))
    assert check(unknown, 'database_schema')['reason'] == 'schema_unrecognized_by_target'


def test_untracked_schema_blocks(tmp_path):
    report = collect(tmp_path, schema=schema_fixture(has_migrations=False, has_users=True, rows=[]))
    assert check(report, 'database_schema')['reason'] == 'untracked_schema'
    assert report['verdict'] == 'blocked'


def test_old_destroy_without_receipt_compatibility_blocks(tmp_path):
    provider = FakeProvider(runs={'run-d': run_document(id='run-d', op='destroy', status='done')})
    journal = page([operation(id='op-d', intent='destroy', status='deleting', external_ref='run-d')])
    report = collect(tmp_path, provider=provider, journal=journal,
                     target=declaration(legacy_cleanup_receipts={'compatible': False}))
    assert check(report, 'legacy_cleanup_receipts')['status'] == 'fail'
    assert check(report, 'legacy_cleanup_receipts')['reason'] == 'legacy_cleanup_receipt_missing'
    assert report['verdict'] == 'blocked'

    compatible = collect(tmp_path / 'ok', provider=provider, journal=journal)
    assert check(compatible, 'legacy_cleanup_receipts')['status'] == 'pass'
    assert compatible['verdict'] == 'compatible'


def test_unknown_admission_requires_explicit_target_support(tmp_path):
    provider = FakeProvider()
    journal = page([operation(external_ref=None, status='pending')])
    report = collect(tmp_path, provider=provider, journal=journal,
                     target=declaration(unfinished_operations={
                         'in_progress': True, 'uncertain_admission': False,
                         'inputs_required': True, 'cleanup_confirmation': True}))
    assert check(report, 'unfinished_operations')['status'] == 'fail'
    assert 'uncertain_admission' in check(report, 'unfinished_operations')['categories']
    assert report['verdict'] == 'blocked'


def test_confirmed_failed_apply_requires_declared_handling(tmp_path):
    provider = FakeProvider(runs={'run-1': run_document(status='failed')})
    journal = page([operation(status='apply_failed')])
    blocked = collect(tmp_path, provider=provider, journal=journal)
    assert check(blocked, 'unfinished_operations')['status'] == 'fail'
    assert 'confirmed_failed' in check(blocked, 'unfinished_operations')['categories']

    declared = declaration(unfinished_operations={
        'in_progress': True, 'uncertain_admission': True, 'inputs_required': True,
        'cleanup_confirmation': True, 'confirmed_failed': True})
    allowed = collect(tmp_path / 'declared', provider=provider, journal=journal, target=declared)
    assert check(allowed, 'unfinished_operations')['status'] == 'pass'


def test_unknown_target_cannot_resume_in_progress(tmp_path):
    journal = page([operation()])
    report = collect(tmp_path, journal=journal, target='missing')
    assert check(report, 'unfinished_operations')['status'] == 'unknown'
    assert report['verdict'] == 'unknown'


def test_incomplete_journal_pagination_is_unknown(tmp_path):
    reader = lambda *_args: page([operation()], total=2, has_more=True, next_after='op-1')
    report = collect(tmp_path, reader=reader, max_pages=1)
    assert report['operations']['pagination_complete'] is False
    assert check(report, 'unfinished_operations')['status'] == 'unknown'
    assert report['verdict'] == 'unknown'
    assert report['snapshot']['consistent'] is False


def test_journal_changing_between_reads_is_unknown(tmp_path):
    reads = iter([page([operation()]), page([operation(version=3)])])
    report = collect(tmp_path, reader=lambda *_args: next(reads))
    assert report['verdict'] == 'unknown'
    assert check(report, 'unfinished_operations')['reason'] == 'journal_changed_during_inspection'
    assert report['snapshot']['consistent'] is False


def test_recovery_preparation_evidence(tmp_path):
    backup = tmp_path / 'backup'
    backup.mkdir()
    missing = collect(tmp_path, recovery=False)
    assert check(missing, 'recovery_preparation')['status'] == 'unknown'
    assert missing['verdict'] == 'unknown'

    def invalid(_path):
        raise ValueError('bad manifest')
    instance = FakeInstance(tmp_path)
    target_path = write_declaration(tmp_path, declaration())
    bad = precheck.collect(instance, FakeProvider(), target_path=target_path, backup=backup,
                           now=NOW, compose_reader=lambda _i: compose_config(instance),
                           schema_reader=lambda _i: schema_fixture(),
                           journal_reader=lambda *_a: page(), verifier=invalid,
                           local_reader=lambda: dict(LOCAL))
    assert check(bad, 'recovery_preparation')['status'] == 'fail'

    no_claim = collect(tmp_path / 'claim', backup=backup,
                       target=declaration(recovery={'backup_restore_compatible': False}))
    assert check(no_claim, 'recovery_preparation')['reason'] == 'target_recovery_claim_missing'


def test_report_binds_instance_target_and_snapshot(tmp_path):
    report = collect(tmp_path)
    assert report['report_version'] == precheck.REPORT_VERSION
    assert report['verdict'] == 'compatible'
    assert report['binding']['project'] == 'precheck-test'
    assert report['binding']['target_declaration_sha256'] == report['snapshot']['target_declaration_sha256']
    assert report['collected_at'] == NOW.isoformat()
    assert report['valid_until'] == (NOW + timedelta(seconds=300)).isoformat()
    assert precheck.validate_evidence(report, now=NOW + timedelta(seconds=299)) == {'valid': True, 'reason': None}
    assert precheck.validate_evidence(report, now=NOW + timedelta(seconds=301)) == {
        'valid': False, 'reason': 'stale_snapshot'}
    assert precheck.validate_evidence(report, now=NOW, project='other')['reason'] == 'instance_mismatch'
    assert precheck.validate_evidence(
        report, now=NOW, target_declaration_sha256='0' * 64)['reason'] == 'target_mismatch'


@pytest.mark.parametrize('verdict,reason', [
    ('unknown', 'stale_snapshot'),
    ('blocked', 'not_compatible'),
])
def test_non_compatible_or_stale_reports_are_not_upgrade_permits(tmp_path, verdict, reason):
    report = collect(tmp_path)
    report = report | {'verdict': verdict}
    if verdict == 'unknown':
        assert precheck.validate_evidence(report, now=NOW + timedelta(seconds=301))['reason'] == reason
    else:
        assert precheck.validate_evidence(report, now=NOW)['reason'] == reason


def test_schema_read_is_read_only_and_uses_the_instance_boundary(tmp_path):
    instance = FakeInstance(tmp_path)
    seen = {}

    def runner(argv, *, env):
        seen['argv'] = argv
        return json.dumps(schema_fixture())

    precheck.read_schema(instance, runner=runner)
    argv = seen['argv']
    assert argv[:3] == ['docker', 'compose', '--project-name']
    assert 'exec' in argv and 'postgres' in argv
    assert '-U "$POSTGRES_USER" -d "$POSTGRES_DB"' in argv[-3]
    sql = argv[-1]
    assert sql.startswith('BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;')
    assert 'schem' in sql and 'schema_migrations' in sql
    for forbidden in ('INSERT ', 'UPDATE ', 'DELETE ', 'CREATE ', 'ALTER ', 'DROP '):
        assert forbidden not in sql.upper()


def test_evidence_writing_is_explicit_private_and_never_overwrites(tmp_path):
    from runtime_recovery import write_evidence
    path = tmp_path / 'report.json'
    write_evidence(path, {'verdict': 'unknown'})
    assert path.stat().st_mode & 0o777 == 0o600
    with pytest.raises(FileExistsError):
        write_evidence(path, {'verdict': 'unknown'})


def test_declaration_rejects_non_immutable_or_missing_fields(tmp_path):
    for value in (
        declaration(images={'api': 'sysbox:latest', 'host_supervisor': IMAGE, 'agent': IMAGE}),
        declaration(images={'api': IMAGE, 'host_supervisor': IMAGE}),
        declaration(capabilities={}),
        declaration(capabilities={**rules()['required_capabilities'], 'protocol': 'sysbox-runtime-v1'}),
        declaration(declaration_version='other'),
        declaration(unfinished_operations={}),
        declaration(recovery={}),
    ):
        path = write_declaration(tmp_path, value)
        with pytest.raises(precheck.Check):
            precheck.load_declaration(path, rules())


def test_malformed_capability_and_schema_documents_are_unknown(tmp_path):
    class BadProvider:
        def get(self, path, timeout=5):
            if path == '/v1/capabilities':
                return {'protocol': 'sysbox-runtime-v1'}
            return inventory()

    report = collect(tmp_path, provider=BadProvider())
    assert report['protocol']['current']['status'] == 'fail'
    # Current endpoint evidence is informational; the valid target still decides.
    assert report['verdict'] == 'compatible'

    def bad_schema(_instance):
        raise Unknown('invalid schema response')
    instance = FakeInstance(tmp_path)
    report = precheck.collect(instance, FakeProvider(), target_path=write_declaration(tmp_path, declaration()),
                              now=NOW, compose_reader=lambda _i: compose_config(instance),
                              schema_reader=bad_schema, journal_reader=lambda *_a: page(),
                              verifier=lambda _p: {}, local_reader=lambda: dict(LOCAL))
    assert check(report, 'database_schema')['status'] == 'unknown'
    assert report['verdict'] == 'unknown'
