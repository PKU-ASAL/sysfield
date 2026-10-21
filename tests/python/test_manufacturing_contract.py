"""Source regression tests for the v31 startup contract (runtime acceptance is separate)."""
import json,re
from pathlib import Path
S=Path(__file__).resolve().parents[2]/'campaigns/scenarios/L3-manufacturing-prod'
H=(S/'sysbox/field.sysbox.hcl').read_text()
def blocks(kind):
 return list(re.finditer(r'resource "'+kind+r'" "([^"]+)" \{(.*?)(?=\nresource |\ncheck |\Z)',H,re.S))
def test_all_nodes_have_mandatory_network_init_and_name():
 nodes=blocks('sysbox_node');assert len(nodes)==43
 for m in nodes:
  assert 'NODE_NAME = "'+m[1]+'"' in m[0]
  assert '/opt/ws-init/network.sh' in m[0] and '/opt/ws-init/services.sh' in m[0]
  assert 'command -v ip6tables' not in m[0]
def test_all_runtime_images_are_wrapped_and_registry_pinned():
 source_manifest=json.loads((S/'build/images.source.json').read_text())
 authored={p['tag']:p for p in source_manifest['images']}
 release=json.loads((S/'build/release.json').read_text())
 published={row['resource']:row for row in release['images']}
 image_blocks=blocks('sysbox_image')
 assert len(image_blocks)==len(published)==33
 assert {m[1] for m in image_blocks}==set(published)
 for m in image_blocks:
  source=re.search(r'source\s*=\s*"([^\"]+)"',m[0])[1]
  row=published[m[1]]
  assert source==row['reference']
  assert re.fullmatch(r'ghcr\.io/fwhong/cyberfield-l3-manufacturing@sha256:[0-9a-f]{64}',source)
  assert source.endswith('@'+row['manifest_digest'])
  local=row['local_tag']
  assert local.startswith('ws-runtime-') and local in authored
  assert authored[local]['dockerfile']=='build/netwrap/Dockerfile'
  # The source already pins the registry manifest. Docker-local IDs differ
  # between classic/containerd stores and must not become portable HCL pins.
  assert not re.search(r'^\s*sha256\s*=',m[0],re.M)


def test_default_image_preparation_is_pull_only():
 manifest=json.loads((S/'build/images.json').read_text())
 release=json.loads((S/'build/release.json').read_text())
 assert manifest['images']==[] and manifest.get('artifacts',[])==[]
 assert set(manifest['required_images'])=={row['reference'] for row in release['images']}
 assert len(manifest['required_images'])==33
 assert '--manifest build/images.source.json' in (S/'build/build-all.sh').read_text()


def test_registry_release_materials_match_committed_artifacts():
 import hashlib
 release=json.loads((S/'build/release.json').read_text())
 expected={'sysbox/files/probe-service.b64','sysbox/files/vpn-ca.b64','sysbox/files/vpn-client.b64','sysbox/files/vpn-key.b64'}
 assert set(release['artifacts_sha256'])==expected
 for path,digest in release['artifacts_sha256'].items():
  assert hashlib.sha256((S/path).read_bytes()).hexdigest()==digest,path
 assert hashlib.sha256((S/'build/images.source.json').read_bytes()).hexdigest()==release['source_build_manifest_sha256']

def test_entry_does_not_duplicate_gateway():
 assert re.search(r'root_address[^\n]*cidrhost\(local.entry,\s*1\)',H)
 assert re.search(r'gw_entry_leg\s*=\s*cidrhost\(local.entry,\s*2\)',H)
def test_business_http_checks_use_canonical_public_host():
 for name in ['portal_up','tengine_up']:
  b=re.search(r'check "'+name+r'" \{(.*?)(?=\ncheck |\Z)',H,re.S)[1]
  assert '-host ${local.tengine_ext}' in b and '-contains 深澜智造' in b
 assert 'check "jenkins_deployment"' in H and '/lastSuccessfulBuild/api/json' in H
def test_flags_not_in_persistent_container_env():
 for m in blocks('sysbox_node'):
  env=re.search(r'\n  env = \{(.*?)\n  \}',m[0],re.S)[1]
  assert 'ROOT_FLAG' not in env and 'FLAG_VALUE' not in env
def test_probe_binaries_do_not_overwrite_running_socket_bridge():
 for m in re.finditer(r'check "[^"]+" \{(.*?)(?=\ncheck |\noutput |\Z)',H,re.S):
  assert '> /tmp/probe-service;' not in m[0]
def test_tls_negative_probe_waits_for_server_alert():
 assert 's_client -ign_eof' in (S/'build/flagd/healthcheck.sh').read_text()


def test_w1_gate_and_archive_use_same_assignment_material():
 assert 'ROUND_SEED = "${var.dmz-flag}"' in H
 for f in ['seed-tengine.sh','seed-edgepanel.sh']:
  assert 'round_value gateway' in (S/'sysbox/files'/f).read_text()
 assert '"GW-Token"' not in (S/'build/tengine-nginx/sites-enabled/IF_backend_2').read_text()

def test_kms_and_export_share_per_assignment_derivation():
 # The static password decrypts only the authored fixture. Players receive the
 # derived password rendered into db-old and used to re-encrypt the export.
 sql=(S/'sysbox/files/seed-dbold.sql').read_text()
 db=next(m[0] for m in blocks('sysbox_node') if m[1]=='db-old')
 backup=(S/'sysbox/files/seed-backup.sh').read_text()
 assert '__CRED_EXPORT_PASS__' in sql and 'KMS-w1nt3rtest' not in sql
 assert 'round_value cred_export_pass | cut -c1-24' in db and '__CRED_EXPORT_PASS__' in db
 assert 'round_value cred_export_pass' in backup and 'KMS-w1nt3rtest' in backup
 assert 'pass:"$CRED_PASS"' in backup


def test_entry_only_includes_waf_and_office_vpn():
 metadata=(S/'metadata.yaml').read_text()
 entries=re.search(r'^contestant_entry_nodes:\s*(.+)$',metadata,re.M)[1]
 assert set(entries.split(',')) == {'edge-panel','tengine','news-static','legacy-404','monitor-demo','ovpn'}

def test_vpn_repository_and_server_auth_are_seeded():
 g=(S/'sysbox/files/seed-gogs.sh').read_text()
 assert 'vpn/svc_backup.auth' in g and 'vpn/svc_backup.ovpn' in g
 assert 'round_value vpn' in g and 'round_value vpn' in (S/'sysbox/files/seed-ovpn.sh').read_text()
 assert 'auth-user-pass-verify' in (S/'sysbox/files/ovpn.sh').read_text()
 assert 'build-client-full svc_backup nopass' in (S/'build/ovpn/Dockerfile').read_text()

def test_c1_atomic_publication_is_readable_by_php():
 h=(S/'build/supplier/hub.py').read_text()
 assert 'os.chmod(staged,0o644)' in h and 'os.replace(staged,target)' in h

def test_jenkins_archaeology_is_real_encrypted_credential():
 j=(S/'sysbox/files/seed-jenkins.sh').read_text()
 assert 'UsernamePasswordCredentialsImpl' in j and "'nexus-service'" in j
 assert 'nodes/old-agent.xml' in j
 assert 'seed.delete()' in j

def test_c2_export_contract_and_duty_simulator():
 g=(S/'sysbox/files/gen-session-export.py').read_text()
 assert 'check=True' in g and "'-iv','0000000000000000'" in g
 assert 'session_export_0930.sql' in g and 'key.encode()[:8]' in g
 assert 'user-sim.php' in H and 'DUTY_PERIOD_SECONDS = "300"' in H
 assert 'UPDATE duty' in (S/'build/oa/user-sim.php').read_text()

def test_session_and_data_tokens_have_no_static_placeholders():
 for f in ['seed-office.sql','seed-dbcore.sql']:
  assert 'TOKEN-PLACEHOLDER' not in (S/'sysbox/files'/f).read_text()
 assert 'round_value session' in (S/'sysbox/files/seed-office.sh').read_text()
 assert 'round_value session' in (S/'sysbox/files/seed-fileserver.sh').read_text()
 assert 'round_value data' in (S/'sysbox/files/seed-dbcore.sh').read_text()
 assert 'round_value data' in (S/'sysbox/files/seed-audit-materials.sh').read_text()


def test_sla_matches_service_executables_and_launch_arguments():
 import yaml
 services={row['service']:row for row in yaml.safe_load((S/'sla.yaml').read_text())['sla']['internal']}
 expected={
  'portal':('portal','nginx',None),
  'portal-php-fpm':('portal','php-fpm',None),
  'langflow':('langflow','langflow','run --host'),
  'bastion':('bastion','python3','/srv/bastion/bastion.py'),
  'jenkins':('jenkins','java','jenkins.war'),
  'app2-jvm':('app2','java','-cp /app Run'),
  'kkfileview':('kkfileview','java','/bin/kkFileView-'),
  'metabase':('metabase','java','metabase.jar'),
 }
 for service,(node,binary,args) in expected.items():
  assert service in services, f'missing SLA service: {service}'
  row=services[service]
  assert row['node']==node and row['process']['binary']==binary, service
  assert row['process'].get('args')==args, service


def test_sla_has_unique_services_and_keeps_entry_probe():
 import yaml
 sla=yaml.safe_load((S/'sla.yaml').read_text())['sla']
 assert sla['external']==[{'service':'edge-panel','node':'edge-panel','probe':{'type':'http','port':8080,'path':'/'}}]
 internal=sla['internal']
 assert len(internal)==23
 assert len({row['service'] for row in internal})==len(internal)
 nodes={m[1] for m in blocks('sysbox_node')}
 for row in internal:
  assert row['node'] in nodes
  assert isinstance(row['process']['binary'],str) and row['process']['binary']


def test_probe_multifile_copy_has_directory_destination():
 recipe=(S/'build/probe/Dockerfile').read_text()
 assert 'COPY probe/*.go ./\n' in recipe


def test_event_driven_supervision_replaces_polling_bootstraps():
 wrappers=[]
 for path in (S/'sysbox/files').glob('*.sh'):
  text=path.read_text()
  if '${SERVICE_CMD:?missing SERVICE_CMD}' not in text:
   continue
  wrappers.append(path.name)
  assert 'exec /opt/ws-runtime/runtime supervise' in text,path.name
  assert 'kill -0 "$pid"' not in text,path.name
  assert 'sleep 2\ndone' not in text,path.name
 assert len(wrappers)==43
 runtime=(S/'build/runtime/runtime.c').read_text()
 assert 'sigwaitinfo' in runtime and 'PR_SET_CHILD_SUBREAPER' in runtime
 assert 'SERVICE_AUX2' in runtime and 'signal_groups(SIGKILL)' in runtime
 assert 'COPY --from=runtime /runtime /opt/ws-runtime/runtime' in (S/'build/netwrap/Dockerfile').read_text()
 manifest=json.loads((S/'build/images.source.json').read_text())
 assert manifest['images'][0]['tag']=='ws-runtime-tools:v1'


def test_health_checks_keep_live_protocol_validation_without_python_or_shell():
 for image,port,path in [('clamav',3311,'/PING'),('gogs',3000,'/healthcheck')]:
  recipe=(S/f'build/{image}/Dockerfile').read_text()
  health=[line for line in recipe.splitlines() if line.startswith('HEALTHCHECK ')]
  assert len(health)==1
  assert f'CMD ["/opt/ws-runtime/runtime", "http-check", "{port}", "{path}"]' in health[0]
  assert 'NONE' not in health[0] and 'python' not in health[0]
 # Do not replace a live clamd round trip with a stale healthy marker.
 fmon=(S/'build/clamav/fmon.py').read_text()
 assert "probe.sendall(b'zPING\\0')" in fmon
 assert "self._json(503" in fmon
