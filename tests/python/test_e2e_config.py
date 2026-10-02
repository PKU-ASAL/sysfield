"""Resolve Compose without starting containers; only synthetic credentials."""
import json
from pathlib import Path
import subprocess
import sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from tests.e2e.harness.stack import Stack


def stack(tmp_path):
    return Stack(tmp_path, 'cyberfield-e2e-0123456789', {
        'web': 42100, 'idp': 42101, 'sysbox': 42102, 'wg_control': 42103,
        'wg_data': 42104, 'postgres': 42105, 'sysbox_postgres': 42106,
        'api': 42107, 'gateway': 42108,
    }, '0'*64, '1'*64)


def test_harness_uses_shared_base_and_override(tmp_path, monkeypatch):
    s=stack(tmp_path)
    calls=[]
    monkeypatch.setattr(subprocess, 'run', lambda argv, **kw: calls.append((argv,kw)) or subprocess.CompletedProcess(argv,0,'',''))
    s._compose('config', '--quiet')
    argv, kw=calls[0]
    assert str(ROOT/'deploy/compose.yaml') in argv
    assert str(ROOT/'tests/e2e/compose.override.yaml') in argv
    assert '--env-file' in argv
    assert kw['env']['COMPOSE_PROFILES']=='dataplane'


def test_e2e_does_not_inherit_production_selectors(tmp_path, monkeypatch):
    monkeypatch.setenv('CYBERFIELD_DATA_DIR', '/production')
    monkeypatch.setenv('SYSBOX_HOST_HOME_DIR', '/production/sysbox')
    monkeypatch.setenv('OAUTH_CLIENT_SECRET', 'production-secret')
    monkeypatch.setenv('COMPOSE_PROFILES', 'host-observer')
    env=stack(tmp_path).environment()
    assert env.get('CYBERFIELD_DATA_DIR')==str(tmp_path/'state')
    assert env.get('SYSBOX_HOST_HOME_DIR') is None
    assert env.get('OAUTH_CLIENT_SECRET') != 'production-secret'
    assert env.get('COMPOSE_PROFILES') == 'dataplane'


def test_resolved_e2e_mounts_and_ports_are_test_owned(tmp_path):
    s=stack(tmp_path)
    assert (ROOT/'tests/e2e/compose.override.yaml').exists()
    result=s._compose('config','--format','json',capture_output=True)
    config=json.loads(result.stdout)
    services=config['services']
    assert {'cyberfieldd','web','sysbox-agent','mock-uaaa'} <= set(services)
    assert 'tetragon' not in services
    for service in services.values():
        for mount in service.get('volumes',[]):
            if mount['type']=='bind' and mount['target'] in ('/var/lib/sysbox','/var/cache/sysbox','/data'):
                assert Path(mount['source']).is_relative_to(tmp_path)
    assert len(services['web']['ports'])==1
    assert services['web']['ports'][0]['published']=='42100'
    assert len(services['sysbox-api']['ports'])==1
    assert services['sysbox-api']['ports'][0]['published']=='42102'
    assert services['cyberfieldd']['environment']['OAUTH_CLIENT_SECRET']=='cyberfield-e2e-secret'
    for name in ('postgres','sysbox-postgres'):
        assert any(v['type']=='tmpfs' and v['target']=='/var/lib/postgresql/data' for v in services[name]['volumes'])
        assert not any(v['type']=='volume' and v['target']=='/var/lib/postgresql/data' for v in services[name]['volumes'])


def test_observability_stack_enables_real_consumers_and_private_runtime(tmp_path):
    s=stack(tmp_path)
    s.profiles=('dataplane','telemetry','host-observer')
    s.ports.update(loki=42109,prometheus=42110,grafana=42111,process_exporter=42112)
    config=json.loads(s._compose('config','--format','json',capture_output=True).stdout)
    services=config['services']
    assert {'tetragon','cyberfield-obs','cyberfield-process-exporter','loki','prometheus'}<=set(services)
    mount=next(v for v in services['tetragon']['volumes'] if v['target']=='/var/run/cilium/tetragon')
    assert Path(mount['source']).is_relative_to(tmp_path)
    for name in ('loki','prometheus','grafana','cyberfield-process-exporter'):
        assert len(services[name]['ports'])==1
        assert services[name]['ports'][0]['host_ip']=='127.0.0.1'
    assert services['tetragon']['image']=='quay.io/cilium/tetragon:v1.0.0'


def test_observation_writer_identity_is_not_mounted_by_samplers(tmp_path):
    s=stack(tmp_path);s.profiles=('dataplane','telemetry','host-observer')
    s.ports.update(loki=42109,prometheus=42110,grafana=42111,process_exporter=42112)
    services=json.loads(s._compose('config','--format','json',capture_output=True).stdout)['services']
    def mounts(name):return {m.get('source') for m in services[name].get('volumes',[]) if m['type']=='volume'}
    writer=next(m['source'] for m in services['cyberfield-obs']['volumes'] if m['target']=='/run/observation-identity')
    assert writer in mounts('cyberfieldd')
    assert writer not in mounts('cyberfield-process-exporter')
    assert writer not in mounts('sla-collector')
