from pathlib import Path
import yaml

ROOT = Path(__file__).resolve().parents[2]


def test_worker_is_unprivileged_and_has_no_provider_or_admin_access():
    services = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']
    worker = services['sysbox-agent']
    assert worker['user'] == '32000:32000'
    assert worker['read_only'] is True
    assert worker['cap_drop'] == ['ALL']
    assert 'no-new-privileges:true' in worker['security_opt']
    assert not worker.get('privileged') and not worker.get('cap_add')
    assert worker.get('pid') != 'host'
    assert not {'SYSBOX_API_TOKEN', 'SYSBOX_STATE_BACKEND'} & worker.get('environment', {}).keys()
    mounts = str(worker['volumes'])
    assert 'docker.sock' not in mounts and '/var/run/netns' not in mounts
    assert '/var/cache/sysbox' not in mounts and 'signing' not in mounts
    assert '/etc/sysbox-worker' in mounts and '/run/sysbox-host' in mounts


def test_host_owns_execution_and_uses_same_image():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    services = config['services']
    host = services['sysbox-host']
    assert host['profiles'] == ['access']
    assert host['image'] == services['sysbox-api']['image'] == services['sysbox-agent']['image']
    assert host['network_mode'] == 'host'
    assert 'host-supervisor' in host['command']
    assert 'sysbox-host' in config['x-sysfield-host-access']['docker-socket']
    assert 'sysbox-agent' not in config['x-sysfield-host-access']['docker-socket']


def test_worker_configuration_and_identity_contain_no_admin_material():
    import sys
    sys.path.insert(0, str(ROOT / 'scripts'))
    from sysbox_setup import configurations, validate_identity
    files = configurations({'host_backend': 'postgres://test-only'}, 'local-docker')
    host = yaml.safe_load(files['host/sysbox.yaml'])
    worker = yaml.safe_load(files['worker/agent.yaml'])
    assert host['state']['backend'] == 'postgres://test-only'
    assert 'state' not in worker and 'api' not in worker
    assert worker['agent']['execution_session_file'].startswith('/var/lib/sysbox-agent/')
    import pytest
    identity = {'id': 'local-docker', 'api_url': 'http://localhost', 'secret': 'fixture'}
    validate_identity(identity, 'local-docker', 'http://localhost')
    for bad in ({**identity, 'token': 'admin'}, {**identity, 'api_url': 'http://other'}, {**identity, 'id': 'other'}):
        with pytest.raises(ValueError):
            validate_identity(bad, 'local-docker', 'http://localhost')


def test_vm_provider_mounts_do_not_reintroduce_worker_privileges():
    services = yaml.safe_load((ROOT / 'deploy/optional/vm/compose.vm.yml').read_text())['services']
    assert set(services) == {'sysbox-host'}
    assert services['sysbox-host']['devices']


def test_api_healthcheck_authenticates_without_printing_token():
    api = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']['sysbox-api']
    probe = api['healthcheck']['test']
    assert probe[0] == 'CMD-SHELL'
    assert 'Authorization: Bearer $$SYSBOX_API_TOKEN' in probe[1]
    assert '>/dev/null' in probe[1]


def test_vm_artifact_endpoint_serves_the_portable_scenario_sources_read_only():
    import re
    server = yaml.safe_load((ROOT / 'deploy/optional/vm/compose.vm-artifacts.yml').read_text())['services']['vm-artifacts']
    published = {port.rsplit(':', 1)[0] for port in server['ports']}
    assert server['volumes'] == ['${SYSBOX_VM_ARTIFACT_DIR:?set SYSBOX_VM_ARTIFACT_DIR}:/usr/share/nginx/html:ro']
    sources = re.findall(r'source\s*=\s*"http://([^/"]+)/', (ROOT / 'campaigns/scenarios/test/L3-windows-ad-rbcd/sysbox/field.sysbox.hcl').read_text())
    assert sources and set(sources) == published == {'127.0.0.1:41987'}


def test_vm_artifacts_in_test_bundles_use_portable_sources():
    import re
    from urllib.parse import urlsplit

    from scripts import scenario_preflight

    server = yaml.safe_load((ROOT / 'deploy/optional/vm/compose.vm-artifacts.yml').read_text())['services']['vm-artifacts']
    worker_url = f"http://{server['ports'][0].rsplit(':', 1)[0]}/"
    for key, plan in scenario_preflight.load_catalog().items():
        if not key.startswith('test/') or not plan['files']:
            continue
        bundle = ROOT / 'campaigns/scenarios' / key
        verified = scenario_preflight.requirements(bundle)
        topology = '\n'.join((bundle / path).read_text() for path in verified['hcl_sha256'])
        resources = dict(re.findall(r'^resource "sysbox_(?:kernel|image)" "([^"]+)" \{\n(.*?)^\}', topology, re.M | re.S))
        for artifact in verified['files']:
            body = resources[artifact['resource']]
            source = artifact['source']
            url = urlsplit(source)
            assert url.scheme in {'http', 'https'} and url.hostname, (key, artifact['resource'], source)
            if url.hostname == '127.0.0.1':
                assert source.startswith(worker_url), (key, artifact['resource'], source)
            assert re.search(r'^\s*source\s*=\s*"([^"]+)"', body, re.M)[1] == source
            assert re.search(r'^\s*sha256\s*=\s*"([a-f0-9]{64})"', body, re.M)[1] == artifact['sha256']
