"""Recovery diagnostics must never turn missing evidence into permission to retry."""
import importlib.util
import json
from pathlib import Path
import sys

import pytest

SCRIPTS = Path(__file__).resolve().parents[2] / 'scripts'
sys.path.insert(0, str(SCRIPTS))
import runtime_recovery as recovery


def operation(**updates):
    value = dict(id='op-1', assignment_id='a-1', generation=1, version=2,
                 intent='apply', status='running', topology='cf-team-g1',
                 operation_key='key:1', external_ref='run-1', apply_deadline=None)
    return value | updates


def run(**updates):
    return dict(id='run-1', topology='cf-team-g1', operation_key='key:1',
                op='apply', status='running', inputs_required=False) | updates


def inventory(**updates):
    return dict(resources=[], active_operations=[], state_exists=True, metadata_exists=True) | updates


def test_identity_mismatch_never_authorizes_recovery():
    with pytest.raises(recovery.Unknown):
        recovery.validate_run(operation(), run(operation_key='different'))


@pytest.mark.parametrize('payload', [{}, inventory(resources=None), inventory(state_exists=1)])
def test_malformed_inventory_is_unknown(payload):
    with pytest.raises(recovery.Unknown):
        recovery.validate_inventory(payload)


def test_projection_excludes_private_payload():
    observed = recovery.validate_run(operation(), run(error='SECRET', inputs={'flag': 'SECRET'}))
    assert 'SECRET' not in json.dumps(observed)
    safe = recovery.validate_inventory(inventory(resources=[{'private': 'SECRET'}]))
    assert safe['resource_count'] == 1
    assert 'SECRET' not in json.dumps(safe)


def test_uncertain_admission_keeps_key():
    result = recovery.classify(operation(external_ref=None, status='pending'), None, recovery.validate_inventory(inventory()))
    assert result['classification'] == 'uncertain_admission'
    assert 'same' in result['recommendation']


def test_confirmed_failed_apply_requires_business_reset_not_guest_retry():
    result = recovery.classify(operation(status='apply_failed'), recovery.validate_run(operation(), run(status='failed')), recovery.validate_inventory(inventory()))
    assert result['classification'] == 'confirmed_failed'
    assert 'reset' in result['recommendation']


def test_expired_is_not_proof_of_failure():
    result = recovery.classify(operation(apply_deadline='2000-01-01T00:00:00Z'), recovery.validate_run(operation(), run()), recovery.validate_inventory(inventory()))
    assert result['classification'] == 'expired_unconfirmed'
    assert 'retry' in result['recommendation']


def test_evidence_is_private_and_does_not_overwrite(tmp_path):
    path = tmp_path / 'evidence.json'
    recovery.write_evidence(path, {'safe': True})
    assert path.stat().st_mode & 0o777 == 0o600
    with pytest.raises(FileExistsError):
        recovery.write_evidence(path, {})
    link = tmp_path / 'link'
    link.symlink_to(path)
    with pytest.raises(FileExistsError):
        recovery.write_evidence(link, {})


def test_query_is_readonly_bounded_and_omits_private_fields():
    query = recovery.journal_query(10, 'op-1')
    assert 'READ ONLY' in query and 'statement_timeout' in query
    assert 'LIMIT 11' in query and "id > 'op-1'" in query
    assert 'last_error' not in query and 'input_digest' not in query
    with pytest.raises(ValueError):
        recovery.journal_query(10, "'; DELETE FROM assignments; --")


class FakeInstance:
    project = 'diagnostic-test'


class FakeProvider:
    def __init__(self, runs=None):
        self.paths = []
        self.runs = runs or run()

    def get(self, path, timeout):
        assert 0 < timeout <= 5
        self.paths.append(path)
        return self.runs if '/runs/' in path else inventory()


def page(**changes):
    return dict(total=1, operations=[operation()], has_more=False, next_after=None) | changes


def test_diagnosis_only_reads_known_run_and_exact_topology():
    provider = FakeProvider()
    report = recovery.diagnose(FakeInstance(), provider, journal_reader=lambda *args: page())
    assert provider.paths == ['/v1/runs/run-1', '/v1/topologies/cf-team-g1/cleanup-inspection']
    assert report['snapshot_consistent'] and not report['unknown']


def test_controller_interleaving_invalidates_recommendations():
    reads = iter([page(), page(operations=[operation(version=3)])])
    report = recovery.diagnose(FakeInstance(), FakeProvider(), journal_reader=lambda *args: next(reads))
    assert report['unknown'] and not report['snapshot_consistent']
    assert report['operations'][0]['classification'] == 'changed_during_inspection'


def test_malformed_run_is_unknown_not_empty():
    report = recovery.diagnose(FakeInstance(), FakeProvider({'error': 'SECRET'}), journal_reader=lambda *args: page())
    assert report['unknown']
    assert report['operations'][0]['classification'] == 'unknown'
    assert 'SECRET' not in json.dumps(report)


def test_missing_receipt_does_not_invent_provider_run():
    provider = FakeProvider()
    recovery.diagnose(FakeInstance(), provider, journal_reader=lambda *args: page(operations=[operation(external_ref=None)]))
    assert provider.paths == ['/v1/topologies/cf-team-g1/cleanup-inspection']


@pytest.mark.parametrize('url', ['file:///etc/passwd', 'http://name:SECRET@localhost', 'https://host/?token=SECRET', 'http://host/v1'])
def test_provider_rejects_credential_or_non_origin_urls(url):
    with pytest.raises(ValueError):
        recovery.Provider(url)


def test_database_commands_are_scoped_and_readonly(monkeypatch, tmp_path):
    import instance
    env = tmp_path / '.env'
    env.write_text('SYSFIELD_DATA_DIR=' + str(tmp_path / 'state'))
    context = instance.resolve_instance(project='diagnostic-test', env_file=env, caller_cwd=tmp_path, environ={})
    def command(argv, *, env):
        assert argv[:5] == ['docker', 'compose', '--project-name', 'diagnostic-test', '--env-file']
        assert 'exec' in argv and 'postgres' in argv
        assert 'READ ONLY' in argv[-1] and 'LIMIT 2' in argv[-1]
        assert '-U "$POSTGRES_USER" -d "$POSTGRES_DB"' in argv[-3]
        return json.dumps(dict(total=2, operations=[operation(), operation(id='op-2')]))
    monkeypatch.setattr(recovery, 'bounded_command', command)
    result = recovery.read_journal(context, 1, '')
    assert result['has_more'] and result['next_after'] == 'op-1'
    assert len(result['operations']) == 1


@pytest.mark.parametrize('bad', ['garbage', '{}', '{"total": 0,"operations":[{}]}'])
def test_bad_database_result_never_reports_zero(monkeypatch, tmp_path, bad):
    import instance
    env = tmp_path / '.env'
    env.write_text('SYSFIELD_DATA_DIR=' + str(tmp_path / 'state'))
    context = instance.resolve_instance(project='diagnostic-test', env_file=env, caller_cwd=tmp_path, environ={})
    monkeypatch.setattr(recovery, 'bounded_command', lambda *args, **kwargs: bad)
    with pytest.raises(recovery.Unknown):
        recovery.read_journal(context, 1, '')


def test_command_timeout_and_failed_command_do_not_print_private_stderr():
    with pytest.raises(recovery.Unknown, match='budget'):
        recovery.bounded_command([sys.executable, '-c', 'import time; time.sleep(5)'], env={}, timeout=0.02)
    with pytest.raises(recovery.Unknown, match='failed') as error:
        recovery.bounded_command([sys.executable, '-c', 'import sys; print("SECRET",file=sys.stderr); sys.exit(1)'], env={})
    assert 'SECRET' not in str(error.value)


@pytest.mark.parametrize('deadline', [[], {}, '2000-01-01', 12])
def test_invalid_deadline_fails_closed(deadline):
    with pytest.raises(recovery.Unknown):
        recovery.validate_operation(operation(apply_deadline=deadline))


def test_provider_total_deadline_covers_slow_headers():
    import time
    class SlowOpener:
        def open(self, *args, **kwargs):
            time.sleep(5)
    provider = recovery.Provider('http://localhost:39876')
    provider.opener = SlowOpener()
    started = time.monotonic()
    with pytest.raises(recovery.Unknown, match='deadline'):
        provider.get('/v1/runs/run-1', timeout=0.02)
    assert time.monotonic() - started < 1


def test_provider_404_never_becomes_empty_inventory():
    from urllib.error import HTTPError
    class AbsentOpener:
        def open(self, *args, **kwargs):
            raise HTTPError('http://host', 404, 'SECRET', {}, None)
    provider = recovery.Provider('http://localhost:39876')
    provider.opener = AbsentOpener()
    with pytest.raises(recovery.Unknown) as error:
        provider.get('/v1/topologies/cf-test/cleanup-inspection')
    assert 'SECRET' not in str(error.value)


def test_provider_refuses_redirect():
    with pytest.raises(recovery.Unknown):
        recovery.NoRedirect().redirect_request(None, None, 302, '', {}, 'http://other/')


@pytest.mark.parametrize('after,more,unknown,expected', [('', False, False, 0), ('', True, False, 2), ('op-1', False, False, 2), ('', False, True, 2)])
def test_cli_exit_codes_preserve_incomplete_evidence(monkeypatch, capsys, after, more, unknown, expected):
    monkeypatch.setattr(recovery, 'resolve_instance', lambda **kwargs: FakeInstance())
    monkeypatch.setattr(recovery, 'diagnose', lambda *args: dict(unknown=unknown, has_more=more))
    assert recovery.main(['--project', 'diagnostic-test', '--env-file', '/unread.env', '--sysbox-url', 'http://localhost', '--after', after]) == expected
    assert json.loads(capsys.readouterr().out)['unknown'] == unknown


def test_cli_error_does_not_expose_exception_payload(monkeypatch, capsys):
    def fail(**kwargs):
        raise ValueError('SECRET')
    monkeypatch.setattr(recovery, 'resolve_instance', fail)
    assert recovery.main(['--project', 'test', '--env-file', '/unread.env', '--sysbox-url', 'http://localhost']) == 2
    assert 'SECRET' not in capsys.readouterr().out


@pytest.mark.parametrize('total,rows', [(1, []), (3, [operation()])])
def test_incomplete_first_page_is_not_success(monkeypatch, tmp_path, total, rows):
    import instance
    env = tmp_path / '.env'
    env.write_text('SYSFIELD_DATA_DIR=' + str(tmp_path / 'state'))
    context = instance.resolve_instance(project='diagnostic-test', env_file=env, caller_cwd=tmp_path, environ={})
    monkeypatch.setattr(recovery, 'bounded_command', lambda *args, **kwargs: json.dumps({'total': total, 'operations': rows}))
    with pytest.raises(recovery.Unknown):
        recovery.read_journal(context, 10, '')


def test_full_length_domain_topology_is_valid():
    topology = 'cf-' + 'c' * 63 + '-' + 't' * 63 + '-abcdef12-g2147483647'
    assert recovery.validate_operation(operation(topology=topology))['topology'] == topology


@pytest.mark.parametrize('topology', ['cf-../outside', 'cf-a/b', 'cf-a\\b', 'cf-' + 'a' * 256])
def test_topology_path_traversal_or_excess_length_is_refused(topology):
    with pytest.raises(recovery.Unknown):
        recovery.validate_operation(operation(topology=topology))
