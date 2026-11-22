"""Offline recovery on a fresh project, using the real backup tool and real DBs."""
from __future__ import annotations

from dataclasses import replace
import hashlib
import json
import os
from pathlib import Path
import shutil
import secrets
import time
import subprocess
import sys

import pytest

from tests.e2e.harness.api import APIClient, APIError, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.observability import (
 OBSERVABILITY_PROFILES,docker,emit_probe,find_file_event,gateway_events,has_loki_event,
 topology_container,wait_sensor,wait_until,
)
from tests.e2e.harness.recovery import extract_state,reset_loki_checkpoints
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack,ROOT,E2E_ENV
from scripts.instance import resolve_instance
from scripts import state_migration


def snapshot_env(stack):
 """Write a private complete config for the real backup tool, never print it."""
 values={}
 for line in E2E_ENV.read_text().splitlines():
  if line and not line.startswith('#') and '=' in line:
   key,value=line.split('=',1);values[key]=value
 values.update({k:v for k,v in stack.environment().items() if k.startswith(('SYSFIELD_','SYSBOX_','OAUTH_','COMPOSE_','E2E_','GRAFANA_','LOKI_','PROMETHEUS_','PROCESS_EXPORTER_'))})
 path=stack.artifact_dir/'backup.env'
 with path.open('x') as stream:
  os.chmod(path,0o600)
  for key,value in values.items():
   if '\n' in value or "'" in value:raise ValueError('unsupported fixture env value')
   stream.write(f"{key}='{value}'\n")
 return resolve_instance(project=stack.project,env_file=path,caller_cwd=ROOT,environ={},profiles=stack.profiles)


def pg_restore(stack,service,path):
 cid=stack._compose('ps','-q',service,capture_output=True).stdout.strip()
 assert cid
 with path.open('rb') as stream:
  subprocess.run(['docker','exec','-i',cid,'sh','-c','exec pg_restore --exit-on-error -U "$POSTGRES_USER" -d "$POSTGRES_DB"'],stdin=stream,check=True,capture_output=True)


def restored_tokens(stack,backup):
 stack._compose('up','--no-start','--no-deps','--build','api')
 cid=stack._compose('ps','-a','-q','api',capture_output=True).stdout.strip()
 for folder in ('service-tokens','observation-identity'):
  staging=stack.artifact_dir/('restore-'+folder)
  shutil.copytree(backup/folder,staging)
  for path in [staging,*staging.iterdir()]:
   os.chown(path,10001,10001)
   os.chmod(path,0o700 if path.is_dir() else 0o600)
  subprocess.run(['docker','cp','-a',str(staging)+'/.',cid+':/var/lib/sysfield/'+folder],check=True,capture_output=True)


def file_hash(path): return hashlib.sha256(path.read_bytes()).hexdigest()


def test_offline_backup_restores_scores_identities_observations_and_new_competition(tmp_path):
 source=Stack.create(tmp_path/'source',profiles=OBSERVABILITY_PROFILES)
 target=None;source_flow=None;target_flow=None;source_stopped=False
 try:
  endpoints=source.start();wait_sensor(source)
  admin=AdminSession().login(endpoints)
  fixture=replace(load_fixture(ROOT/'tests/e2e/fixtures/campaign.yaml'),campaign_id='e2e-recovery',scenarios=['L1-struts2'],shared_match=True)
  source_flow=CompetitionFlow(admin,Report(),fixture,scenario_root=ROOT/'campaigns/scenarios')
  prepared=source_flow.prepare();source_flow.open();rows=source_flow.wait_ready()
  result=ReferenceContestant().solve(SolveContext(endpoints,prepared.teams[0]['team_token'],tmp_path/'solve-source'))
  assert result.solved and result.score==100,result.error
  row=next(r for r in rows if r['team_id']==prepared.teams[0]['team_id'])
  client=team_session(endpoints,prepared.teams[1]['team_token'])
  marker='cfobs-recovery-data-'+secrets.token_hex(8);started=time.time_ns()
  def seed_evidence():
   container=topology_container(row['topology_name'])
   docker('exec',container,'sh','-c',f'echo fixture > /tmp/{marker}; cat /tmp/{marker}')
   return has_loki_event(gateway_events(client,row['assignment_id'],started),row['topology_name'],marker)
  wait_until('source Loki marker',seed_evidence)
  def refs():return client.get(f"/v1/assignments/{row['assignment_id']}/observations")['observations']
  before_refs=wait_until('source DB observation reference',refs)
  access_code=admin.post(f'/v1/campaigns/{source_flow.campaign_id}/access-code')['access_code']
  code_hash=hashlib.sha256(access_code.encode()).hexdigest()
  del access_code
  scores=admin.get('/v1/scoreboard')
  identity=admin.get('/auth/session')['user']
  source_flow.archive();source_flow.wait_cleanup()
  assert CleanupAssertions.for_stack(source).verify(source_flow.campaign_id).clean
  # Quiescent data, no live leases or containers cloned onto another data plane.
  config=json.loads(source._compose('config','--format','json',capture_output=True).stdout)
  writers=[name for name in config['services'] if name not in ('postgres','sysbox-postgres')]
  source._compose('stop',*writers)
  backup=tmp_path/'backup'
  state_migration.backup(snapshot_env(source),backup)
  state_migration.verify_manifest(backup)
  # A damaged backup must be rejected before any target resource is created.
  corrupt=tmp_path/'corrupt';shutil.copytree(backup,corrupt)
  with (corrupt/'postgres.dump').open('ab') as stream:stream.write(b'corrupt')
  with pytest.raises(ValueError,match='checksum'):state_migration.verify_manifest(corrupt)
  source.stop();source_stopped=True
  target=Stack.create(tmp_path/'target',profiles=OBSERVABILITY_PROFILES)
  # Preserve deployment cryptographic identity and OIDC origin; source is stopped.
  target.ports=dict(source.ports)
  target.agent_id=source.environment()['SYSBOX_AGENT_ID']
  target.observation_volume_id=source.observation_volume_id
  snapshot=json.loads((backup/'containers.private.json').read_text())['containers']
  def config_env(service):
   container=next(c for c in snapshot if c['Config']['Labels'].get('com.docker.compose.service')==service)
   return dict(v.split('=',1) for v in container['Config']['Env'] if '=' in v)
  target.master_key=config_env('api')['SYSFIELD_MASTER_KEY']
  target.control_token=config_env('access')['SYSFIELD_WG_CONTROL_TOKEN']
  target.private_key=config_env('access')['SYSFIELD_WG_PRIVATE_KEY']
  target.artifact_dir.mkdir(parents=True,mode=0o700)
  data=target.artifact_dir/'state'
  # Restore all current signed-host state, not the obsolete sysbox/agent path.
  protected=('sysbox-security','sysbox-agent','sysbox-host')
  original={name:{str(p.relative_to(source.artifact_dir/'state'/name)):file_hash(p)
                  for p in (source.artifact_dir/'state'/name).rglob('*') if p.is_file()}
            for name in protected}
  assert all(original.values())
  for name in ('sysbox',*protected,'observation-consumers','exports'):
   archive=backup/(name+'.tar')
   if archive.exists():extract_state(archive,data/name)
  # Mount BEFORE extraction: do not hide restored data or write archives to rootfs.
  target.prepare_observation_storage()
  (data/'campaigns/.sysfield-observation-volume').unlink()
  extract_state(backup/'campaigns.tar',data/'campaigns',existing_empty=True)
  assert (data/'campaigns/.sysfield-observation-volume').read_text().strip()==target.observation_volume_id
  # Only the copied delivery offsets reset; Loki is deliberately rebuilt empty.
  reset_loki_checkpoints(data/'observation-consumers')
  for name in protected:
   assert original[name]=={str(p.relative_to(data/name)):file_hash(p)
                           for p in (data/name).rglob('*') if p.is_file()}
  target._compose('up','-d','--wait','postgres','sysbox-postgres')
  pg_restore(target,'postgres',backup/'postgres.dump')
  pg_restore(target,'sysbox-postgres',backup/'sysbox-postgres.dump')
  restored_tokens(target,backup)
  if (backup/'process-exporter-state').exists():
   target._compose('up','--no-start','--no-deps','--build','process-exporter')
   exporter=target._compose('ps','-a','-q','process-exporter',capture_output=True).stdout.strip()
   assert exporter
   # The exporter runs as user 0:0; on Docker 27.5 `cp -a` then fails with
   # `getent unable to find entry "0:0" in passwd database`. Without -a the copy keeps the
   # host uid, which is fine because the exporter runs as root and reads it regardless.
   subprocess.run(['docker','cp',str(backup/'process-exporter-state')+'/.',exporter+':/var/lib/process-exporter'],check=True,capture_output=True)
  target.start();wait_sensor(target)
  for name in protected:
   for relative,digest in original[name].items():
    # Operational leases advance, but enrollment identity and authority may not.
    if name=='sysbox-security' or (name=='sysbox-agent' and relative=='identity.json'):
     assert file_hash(data/name/relative)==digest
  cid=target._compose('ps','-q','api',capture_output=True).stdout.strip()
  for folder,file in [('service-tokens','sampler'),('observation-identity','token')]:
   restored=target.artifact_dir/('verified-'+file)
   subprocess.run(['docker','cp',cid+':/var/lib/sysfield/'+folder+'/'+file,str(restored)],check=True,capture_output=True)
   assert file_hash(restored)==file_hash(backup/folder/file)
   restored.unlink()
  # Cookie/session identity, archived scores, DB references and raw evidence survived.
  assert admin.get('/auth/session')['user']==identity
  assert admin.get('/v1/scoreboard')==scores
  restored_code=admin.get(f'/v1/campaigns/{source_flow.campaign_id}/access-code')['access_code']
  assert hashlib.sha256(restored_code.encode()).hexdigest()==code_hash
  del restored_code
  assert admin.get(f"/v1/assignments/{row['assignment_id']}/observations")['observations']==before_refs
  with pytest.raises(APIError) as revoked:
   refs()
  assert revoked.value.status==401
  files=data/'campaigns/observations'
  assert find_file_event(files,row['topology_name'],marker,'process_exec')
  wait_until('restored raw history rebuilt into empty Loki',lambda:has_loki_event(gateway_events(admin,row['assignment_id'],started),row['topology_name'],marker),timeout=120)
  fresh_admin=AdminSession().login(target.endpoints())
  target_flow=CompetitionFlow(fresh_admin,Report(),fixture,scenario_root=ROOT/'campaigns/scenarios')
  new=target_flow.prepare();target_flow.open();target_flow.wait_ready()
  result=ReferenceContestant().solve(SolveContext(target.endpoints(),new.teams[0]['team_token'],tmp_path/'solve-restored'))
  assert result.solved and result.score==100,result.error
  target_flow.archive();target_flow.wait_cleanup()
  assert CleanupAssertions.for_stack(target).verify(target_flow.campaign_id).clean
 finally:
  if target is not None:
   try:
    if target_flow:target_flow.best_effort_cleanup()
    target.capture_diagnostics()
   finally:target.stop()
  if not source_stopped:
   try:
    if source_flow:source_flow.best_effort_cleanup()
    source.capture_diagnostics()
   finally:source.stop()
