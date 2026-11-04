from pathlib import Path
import importlib
import sys
import json
import pytest

ROOT=Path(__file__).resolve().parents[2]
sys.path.insert(0,str(ROOT/'scripts'))


def state():
    assert (ROOT/'scripts/state_migration.py').exists(), 'state migration preflight is missing'
    return importlib.import_module('state_migration')


def test_preflight_is_read_only_and_counts_files(tmp_path):
    source=tmp_path/'old';source.mkdir();(source/'identity.json').write_text('fixture-only')
    destination=tmp_path/'new/sysbox'
    report=state().preflight(source,destination)
    assert report['files']==1
    assert not destination.exists()
    assert (source/'identity.json').read_text()=='fixture-only'


def test_refuses_unknown_existing_destination(tmp_path):
    source=tmp_path/'old';source.mkdir()
    destination=tmp_path/'new';destination.mkdir()
    with pytest.raises(ValueError,match='exists'):
        state().preflight(source,destination)


def test_external_symlink_is_rejected_before_copy(tmp_path):
    source=tmp_path/'old';source.mkdir();(tmp_path/'outside').write_text('not a state file')
    (source/'link').symlink_to(tmp_path/'outside')
    with pytest.raises(ValueError,match='symlink'):
        state().preflight(source,tmp_path/'new')


def test_copy_preserves_identity_permissions_and_source(tmp_path):
    source=tmp_path/'old';source.mkdir();identity=source/'identity.json'
    identity.write_text('fixture-only');identity.chmod(0o600)
    destination=tmp_path/'new/sysbox'
    state().copy_state(source,destination)
    assert identity.read_text()=='fixture-only'
    assert (destination/'identity.json').stat().st_mode & 0o777==0o600
    marker=json.loads((destination.parent/'migration.json').read_text())
    assert marker['source']==str(source.resolve())
    assert marker['destination']==str(destination.resolve())
    assert marker['status']=='copied'


def test_partial_copy_failure_never_writes_success_marker(tmp_path,monkeypatch):
    source=tmp_path/'old';source.mkdir();(source/'file').write_text('data')
    s=state()
    def fail(*args,**kwargs): raise OSError('disk full')
    monkeypatch.setattr(s.shutil,'copytree',fail)
    with pytest.raises(OSError,match='disk full'): s.copy_state(source,tmp_path/'new/sysbox')
    assert (source/'file').read_text()=='data'
    assert not (tmp_path/'new/migration.json').exists()


def test_manifest_verification_detects_modified_backup(tmp_path):
    root=tmp_path/'backup';root.mkdir();(root/'db.dump').write_bytes(b'fixture dump')
    s=state();s.write_manifest(root, {'project':'test'})
    s.verify_manifest(root)
    (root/'db.dump').write_bytes(b'corrupt')
    with pytest.raises(ValueError,match='checksum'):s.verify_manifest(root)


def test_migration_checks_do_not_depend_on_access_profile(tmp_path,monkeypatch):
    import compose
    import instance
    root=tmp_path/'repo';source=root/'deploy/sysbox/.sysbox/api';source.mkdir(parents=True)
    monkeypatch.setattr(compose,'ROOT',root)
    env=tmp_path/'new.env';env.write_text('')
    ctx=instance.resolve_instance(project='review',env_file=env,caller_cwd=tmp_path,environ={},profiles=())
    with pytest.raises(ValueError,match='migration'):
        compose.preflight(ctx)


def test_stale_marker_without_destination_is_rejected(tmp_path,monkeypatch):
    import compose
    import instance
    root=tmp_path/'repo';source=root/'deploy/sysbox/.sysbox/api';source.mkdir(parents=True)
    monkeypatch.setattr(compose,'ROOT',root)
    data=tmp_path/'data';data.mkdir()
    env=tmp_path/'new.env';env.write_text(f'SYSFIELD_DATA_DIR={data}\n')
    (data/'migration.json').write_text(json.dumps({'source':str(source.resolve()),'destination':str(data/'sysbox'),'status':'copied'}))
    ctx=instance.resolve_instance(project='review',env_file=env,caller_cwd=tmp_path,environ={},profiles=())
    with pytest.raises(ValueError,match='migration'):
        compose.preflight(ctx)


def test_restart_loop_is_not_an_offline_maintenance_window(monkeypatch):
    import subprocess
    s=state()
    monkeypatch.setattr(s,'run',lambda *a,**kw:subprocess.CompletedProcess([],0,json.dumps([{'Service':'api','State':'restarting'}]),''))
    with pytest.raises(ValueError,match='maintenance'):
        s.require_stopped(object())


def test_stopped_writers_and_running_databases_are_acceptable(monkeypatch):
    import subprocess
    s=state()
    rows=[{'Service':'api','State':'exited'},{'Service':'postgres','State':'running'}]
    monkeypatch.setattr(s,'run',lambda *a,**kw:subprocess.CompletedProcess([],0,json.dumps(rows),''))
    s.require_stopped(object())


def test_nested_manifest_is_also_checksummed(tmp_path):
    root=tmp_path/'backup';(root/'service-tokens').mkdir(parents=True)
    (root/'service-tokens/manifest.json').write_text('fixture identity')
    (root/'db.dump').write_text('fixture dump')
    s=state();s.write_manifest(root,{})
    (root/'service-tokens/manifest.json').write_text('changed')
    with pytest.raises(ValueError,match='checksum'):s.verify_manifest(root)


def database_fixture():
    def item(name,values):
        return {'Config':{'Labels':{'com.docker.compose.service':name},'Env':[f'{k}={v}' for k,v in values.items()]}}
    rows=[item('postgres',{'POSTGRES_USER':'cf','POSTGRES_PASSWORD':'fixture','POSTGRES_DB':'cf'}),
          item('sysbox-postgres',{'POSTGRES_USER':'sb','POSTGRES_PASSWORD':'fixture','POSTGRES_DB':'sb'}),
          item('api',{'SYSFIELD_DATABASE_URL':'postgres://cf:fixture@postgres:5432/cf'}),
          item('sysbox-api',{'SYSBOX_STATE_BACKEND':'postgres://sb:fixture@sysbox-postgres:5432/sb?topology={topology}'}),
          item('sysbox-agent',{'SYSBOX_STATE_BACKEND':'postgres://sb:fixture@127.0.0.1:35432/sb?topology={topology}'})]
    rows[1]['NetworkSettings']={'Ports':{'5432/tcp':[{'HostIp':'127.0.0.1','HostPort':'35432'}]}}
    return rows


def test_backup_accepts_verified_local_database_targets():
    s=state();assert hasattr(s,'validate_database_targets')
    s.validate_database_targets(database_fixture())


@pytest.mark.parametrize('service', ['sysbox-api','sysbox-agent'])
def test_external_metadata_database_cannot_be_backed_up_as_local(service):
    rows=database_fixture()
    row=next(c for c in rows if c['Config']['Labels']['com.docker.compose.service']==service)
    row['Config']['Env']=['SYSBOX_STATE_BACKEND=postgres://sb:secret-never-print@external:5432/sb']
    s=state();assert hasattr(s,'validate_database_targets')
    with pytest.raises(ValueError,match='external') as error:
        s.validate_database_targets(rows)
    assert 'secret-never-print' not in str(error.value)


def test_database_query_cannot_override_verified_host():
    rows=database_fixture()
    rows[3]['Config']['Env']=['SYSBOX_STATE_BACKEND=postgres://sb:fixture@sysbox-postgres:5432/sb?host=external']
    with pytest.raises(ValueError,match='external'):
        state().validate_database_targets(rows)


def test_control_plane_only_database_backup_does_not_require_an_agent():
    rows=[c for c in database_fixture() if c['Config']['Labels']['com.docker.compose.service']!='sysbox-agent']
    state().validate_database_targets(rows)


def test_legacy_controller_does_not_require_a_new_observation_identity():
    s=state()
    assert hasattr(s,'identity_paths')
    old={'Config':{'Env':['SYSFIELD_SERVICE_IDENTITY_PATH=/var/lib/sysfield/service-tokens/sampler']}}
    assert s.identity_paths(old)==[('service-tokens','sampler')]
    old['Config']['Env'].append('SYSFIELD_OBSERVATION_IDENTITY_PATH=/var/lib/sysfield/observation-identity/token')
    assert s.identity_paths(old)==[('service-tokens','sampler'),('observation-identity','token')]


def test_exporter_snapshot_backup_is_optional_for_old_release():
    assert state().process_state_source([]) is None
    old={'Id':'exporter','Config':{'Labels':{'com.docker.compose.service':'process-exporter'},'Env':[]}}
    assert state().process_state_source([old]) is None


def test_exporter_snapshot_uses_verified_container_volume():
    row={'Id':'exporter','Config':{'Labels':{'com.docker.compose.service':'process-exporter'},'Env':['SYSFIELD_PROCESS_STATE=/var/lib/process-exporter/state.json']},'Mounts':[{'Type':'volume','Destination':'/var/lib/process-exporter','Name':'fixture-state'}]}
    assert state().process_state_source([row])==('exporter','/var/lib/process-exporter')
    row['Mounts']=[]
    with pytest.raises(ValueError,match='state volume'):state().process_state_source([row])


@pytest.mark.parametrize('controller', ['api', 'sysfield-match', 'cyberfieldd'])
def test_backup_accepts_current_and_legacy_controller_labels(controller):
    rows = database_fixture()
    rows[2]['Config']['Labels']['com.docker.compose.service'] = controller
    state().validate_database_targets(rows)


def test_backup_rejects_ambiguous_controller_generations():
    import copy
    rows = database_fixture()
    legacy = copy.deepcopy(rows[2])
    legacy['Config']['Labels']['com.docker.compose.service'] = 'cyberfieldd'
    with pytest.raises(ValueError, match='one local'):
        state().validate_database_targets(rows + [legacy])


def test_exporter_backup_keeps_legacy_snapshot_and_rejects_duplicates():
    import copy
    row = {'Id': 'legacy', 'Config': {'Labels': {'com.docker.compose.service': 'cyberfield-process-exporter'},
            'Env': ['CYBERFIELD_PROCESS_STATE=/var/lib/process-exporter/state.json']},
           'Mounts': [{'Type': 'volume', 'Destination': '/var/lib/process-exporter', 'Name': 'fixture-state'}]}
    assert state().process_state_source([row]) == ('legacy', '/var/lib/process-exporter')
    current = copy.deepcopy(row)
    current['Config']['Labels']['com.docker.compose.service'] = 'process-exporter'
    with pytest.raises(ValueError, match='ambiguous'):
        state().process_state_source([row, current])


def test_signed_host_backup_checks_private_config_database(tmp_path):
    rows = database_fixture()
    rows[-1]['Config']['Env'] = ['SYSBOX_CONFIG=/etc/sysbox-worker/agent.yaml']
    config = tmp_path / 'host'
    config.mkdir()
    (config / 'sysbox.yaml').write_text('state:\n  backend: postgres://sb:fixture@127.0.0.1:35432/sb?topology={topology}\n')
    rows.append({'Config': {'Labels': {'com.docker.compose.service': 'sysbox-host'}, 'Env': []},
                 'Mounts': [{'Destination': '/etc/sysbox-host', 'Type': 'bind', 'Source': str(config)}]})
    state().validate_database_targets(rows)
    (config / 'sysbox.yaml').write_text('state:\n  backend: postgres://sb:fixture@external:5432/sb\n')
    with pytest.raises(ValueError, match='external'):
        state().validate_database_targets(rows)
