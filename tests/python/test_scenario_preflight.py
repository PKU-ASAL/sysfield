"""Read-only dependency checks use temporary artifacts and fake Docker responses."""
import hashlib
import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'scripts'))
import scenario_preflight as preflight
import campaign
import lib


def _bundles(tier: str) -> set[str]:
    root = Path('campaigns/scenarios') / tier
    return {f'{tier}/{p.name}' for p in root.iterdir() if p.is_dir()} if root.is_dir() else set()


def test_scenarios_live_only_in_lifecycle_tiers():
    root = Path('campaigns/scenarios')
    assert {p.name for p in root.iterdir() if p.is_dir()} == {'test', 'prod', 'archive'}


def test_repository_campaign_definitions_name_importable_bundles():
    import yaml
    definitions = sorted(Path('campaigns').glob('*.yaml'))
    assert definitions
    for definition in definitions:
        for entry in yaml.safe_load(definition.read_text()).get('scenarios') or []:
            name = entry['scenario'] if isinstance(entry, dict) else entry
            assert lib.scenario_dir(name).is_dir(), f'{definition.name}: {name}'


def test_inventory_covers_every_prod_bundle_and_no_archived_one():
    catalog = preflight.load_catalog()
    tiers = preflight.catalog_tiers(catalog)
    assert _bundles('prod') <= set(catalog), 'every prod bundle needs a reviewed inventory entry'
    assert not {key for key, tier in tiers.items() if tier == 'archive'}, 'archived bundles are not preflighted'
    present = _bundles('prod') | _bundles('test')
    assert set(catalog) <= present, 'inventory entries must point at existing bundles'
    for key in catalog:
        plan = preflight.requirements(Path('campaigns/scenarios') / key)
        assert plan['images'] or plan['files']


def test_bundle_name_matches_declared_difficulty_and_tier():
    import yaml
    for tier in ('prod', 'test'):
        for key in sorted(_bundles(tier)):
            meta = yaml.safe_load((Path('campaigns/scenarios') / key / 'metadata.yaml').read_text(encoding='utf-8'))
            name = key.split('/', 1)[1]
            assert name.startswith(f"{meta['difficulty']}-"), (key, meta['difficulty'])
            assert meta.get('substrate') in {'docker', 'firecracker', 'libvirt', 'mixed'}, key
            if 'state' in meta:
                assert meta['state'] == tier, key
            if tier == 'prod':
                assert meta.get('state') == 'prod', key


def test_archived_bundle_is_not_preflighted():
    with pytest.raises(ValueError, match='archived'):
        preflight.requirements(Path('campaigns/scenarios/archive/L3-five-tier'))


def test_changed_topology_cannot_reuse_verified_requirements(tmp_path, monkeypatch):
    bundle = tmp_path / 'scenarios' / 'test' / 'example'
    (bundle / 'sysbox').mkdir(parents=True)
    (bundle / 'sysbox/main.hcl').write_text('changed')
    catalog = tmp_path / 'catalog.json'
    catalog.write_text(json.dumps({'test/example': {'hcl_sha256': {'sysbox/main.hcl': '0'*64}, 'images': [], 'files': []}}))
    monkeypatch.setattr(preflight, 'CATALOG', catalog)
    monkeypatch.setattr(preflight, 'SCENARIOS_ROOT', tmp_path / 'scenarios')
    with pytest.raises(ValueError, match='HCL'):
        preflight.requirements(bundle)


def test_bundle_outside_tiers_has_no_inventory_key(tmp_path):
    with pytest.raises(ValueError, match='not under'):
        preflight.scenario_key(tmp_path / 'stray')


def test_unknown_target_never_probes_docker(monkeypatch):
    monkeypatch.delenv('SYSFIELD_PREFLIGHT_HOST', raising=False)
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: pytest.fail('must not probe unidentified host'))
    with pytest.raises(ValueError, match='SYSFIELD_PREFLIGHT_HOST'):
        preflight.check_host()


def test_remote_docker_daemon_is_rejected(monkeypatch):
    monkeypatch.setenv('SYSFIELD_PREFLIGHT_HOST', 'local')
    monkeypatch.setenv('DOCKER_HOST', 'ssh://other')
    with pytest.raises(ValueError, match='Docker'):
        preflight.check_host()


def test_image_digest_and_architecture_are_verified(monkeypatch):
    digest = 'registry.example/lab@sha256:' + 'a'*64
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{'Architecture': 'amd64', 'RepoDigests': [digest]}])
    assert preflight.check_image({'source': digest, 'architecture': 'amd64'})['pinned']
    with pytest.raises(ValueError, match='digest'):
        preflight.check_image({'source': digest.replace('a'*64, 'b'*64), 'architecture': 'amd64'})
    with pytest.raises(ValueError, match='architecture'):
        preflight.check_image({'source': digest, 'architecture': 'arm64'})


def test_missing_and_corrupt_vm_artifacts_fail(tmp_path):
    path = tmp_path / 'rootfs.ext4'
    item = {'source': str(path), 'sha256': hashlib.sha256(b'expected').hexdigest()}
    with pytest.raises(ValueError, match='artifact'):
        preflight.check_file(item)
    path.write_bytes(b'wrong')
    with pytest.raises(ValueError, match='SHA-256'):
        preflight.check_file(item)
    path.write_bytes(b'expected')
    preflight.check_file(item)


def test_campaign_checks_all_before_first_publication(tmp_path, monkeypatch):
    fixture = tmp_path / 'campaign.yaml'
    fixture.write_text('campaign_id: test\nteams: [{id: red}]\nscenarios: [L1-struts2, L2-records-intranet]\n')
    checked = []
    def check(bundle):
        checked.append(bundle.name)
        if len(checked) == 2:
            raise ValueError('missing artifact')
    monkeypatch.setattr(preflight, 'preflight', check)
    monkeypatch.setattr(lib, 'publish_scenario', lambda *args: pytest.fail('published before complete preflight'))
    monkeypatch.setattr(lib, 'Tee', lambda *args: sys.stdout)
    monkeypatch.setattr(campaign, 'multi_host_instance', lambda: False)
    with pytest.raises(SystemExit, match='missing artifact'):
        campaign.cmd_up(SimpleNamespace(file=fixture, api_url='http://unused', timeout=1))
    assert checked == ['L1-struts2', 'L2-records-intranet']


def test_remote_context_overrides_local_docker_host(monkeypatch):
    monkeypatch.setenv('SYSFIELD_PREFLIGHT_HOST', 'local')
    monkeypatch.setenv('DOCKER_HOST', 'unix:///var/run/docker.sock')
    monkeypatch.setenv('DOCKER_CONTEXT', 'remote')
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{'Endpoints': {'docker': {'Host': 'tcp://remote:2376'}}}])
    with pytest.raises(ValueError, match='remote'):
        preflight.check_host()


def test_preflight_reports_missing_dependencies_without_runtime_mutations(monkeypatch):
    monkeypatch.setattr(preflight, 'requirements', lambda path: {'images': [{'resource': 'app', 'source': 'example/app:v1', 'architecture': 'amd64'}], 'files': []})
    monkeypatch.setattr(preflight, 'check_host', lambda: None)
    calls = []
    def docker(*args):
        calls.append(args)
        raise ValueError('missing image')
    monkeypatch.setattr(preflight, 'docker_json', docker)
    with pytest.raises(ValueError, match='app: missing image'):
        preflight.preflight(Path('bundle'))
    assert calls == [('image', 'inspect', 'example/app:v1')]


def test_tag_only_image_is_explicitly_not_reproducible(monkeypatch, capsys):
    monkeypatch.setattr(preflight, 'requirements', lambda path: {'images': [{'resource': 'app', 'source': 'example/app:v1', 'architecture': 'amd64'}], 'files': []})
    monkeypatch.setattr(preflight, 'check_host', lambda: None)
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{'Architecture': 'amd64', 'Id': 'sha256:local'}])
    result = preflight.preflight(Path('bundle'))
    assert not result['reproducible_images']
    assert 'not digest-pinned' in capsys.readouterr().out


def test_vm_host_without_kvm_is_rejected(monkeypatch):
    monkeypatch.setattr(preflight.platform, 'machine', lambda: 'x86_64')
    monkeypatch.setattr(preflight.Path, 'exists', lambda self: False)
    with pytest.raises(ValueError, match='/dev/kvm'):
        preflight.check_vm()


@pytest.mark.parametrize("scheme", ["http", "https"])
def test_http_artifact_checks_bytes_not_just_status(monkeypatch, scheme):
    import subprocess
    item = {'source': f'{scheme}://example.test/kernel', 'sha256': hashlib.sha256(b'kernel').hexdigest()}
    def run(argv, **kwargs):
        assert argv[-1] == item['source']
        assert kwargs['timeout'] == 120
        return subprocess.CompletedProcess(argv, 0, item['sha256'] + '\n')
    monkeypatch.setattr(preflight.subprocess, 'run', run)
    preflight.check_file(item)
    monkeypatch.setattr(preflight.subprocess, 'run', lambda *a, **kw: subprocess.CompletedProcess(a[0], 0, 'b'*64))
    with pytest.raises(ValueError, match='SHA-256'):
        preflight.check_file(item)


def test_vm_architecture_must_match_runtime_host(monkeypatch):
    import platform
    monkeypatch.setattr(platform, 'machine', lambda: 'aarch64')
    with pytest.raises(ValueError, match='architecture'):
        preflight.check_vm('amd64')


def test_https_artifact_has_hard_process_deadline(monkeypatch):
    import subprocess
    calls = []
    def slow(*args, **kwargs):
        calls.append(args)
        assert kwargs['timeout'] == 120
        raise subprocess.TimeoutExpired(args[0], 120)
    monkeypatch.setattr(preflight.subprocess, 'run', slow)
    with pytest.raises(ValueError, match='artifact'):
        preflight.check_file({'source': 'https://example.test/kernel', 'sha256': 'a'*64})

    assert len(calls) == 1


def test_local_context_checks_linux_daemon(monkeypatch):
    monkeypatch.setenv('SYSFIELD_PREFLIGHT_HOST', 'local')
    monkeypatch.delenv('DOCKER_HOST', raising=False)
    monkeypatch.delenv('DOCKER_CONTEXT', raising=False)
    calls = []
    def docker(*args):
        calls.append(args)
        return [{'Endpoints': {'docker': {'Host': 'unix:///var/run/docker.sock'}}}] if args[0] == 'context' else {'OSType': 'linux'}
    monkeypatch.setattr(preflight, 'docker_json', docker)
    preflight.check_host()
    assert [args[0] for args in calls] == ['context', 'info']


def test_single_scenario_preflight_failure_does_not_publish(monkeypatch):
    import scenario
    def fail(bundle):
        raise ValueError('missing artifact')
    monkeypatch.setattr(preflight, 'preflight', fail)
    monkeypatch.setattr(lib, 'publish_scenario', lambda *args: pytest.fail('unexpected publication'))
    with pytest.raises(SystemExit, match='missing artifact'):
        scenario.cmd_up(SimpleNamespace(name='L1-struts2', api_url='http://unused'))


def test_oci_explicit_sha256_matches_sysbox_image_id(monkeypatch):
    item = {'source': 'frrouting/frr:latest', 'architecture': 'amd64', 'sha256': 'sha256:' + 'a' * 64}
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{'Architecture': 'amd64', 'Id': 'sha256:' + 'b' * 64}])
    with pytest.raises(ValueError, match='digest'):
        preflight.check_image(item)
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{'Architecture': 'amd64', 'Id': 'sha256:' + 'a' * 64}])
    assert preflight.check_image(item)['pinned']
    item['sha256'] = 'a' * 64
    assert preflight.check_image(item)['pinned']


def test_reviewed_inventory_preserves_literal_oci_digest_constraints():
    import re
    catalog = preflight.load_catalog()
    for name, plan in catalog.items():
        text = '\n'.join(p.read_text() for p in (Path('campaigns/scenarios') / name / 'sysbox').rglob('*.hcl'))
        images = {item['resource']: item for item in plan['images']}
        for resource, body in re.findall(r'^resource "sysbox_image" "([^"]+)" \{\n(.*?)^\}', text, re.M | re.S):
            if resource not in images:
                continue
            digest = re.search(r'^\s*sha256\s*=\s*"([^"]+)"', body, re.M)
            assert images[resource].get('sha256') == (digest.group(1) if digest else None), (name, resource)


def test_libvirt_vm_does_not_require_firecracker(monkeypatch):
    import stat
    monkeypatch.setattr(preflight.platform, 'machine', lambda: 'x86_64')
    monkeypatch.setattr(preflight.Path, 'exists', lambda self: True)
    monkeypatch.setattr(preflight.Path, 'stat', lambda self: SimpleNamespace(st_mode=stat.S_IFCHR))
    monkeypatch.setattr(preflight.os, 'access', lambda *args: True)
    monkeypatch.setattr(preflight, 'check_libvirt', lambda: None)
    monkeypatch.delenv('SYSBOX_FIRECRACKER_BINARY', raising=False)
    preflight.check_vm('amd64', 'libvirt')


@pytest.mark.parametrize('prefixed', [True, False])
def test_explicit_oci_digest_accepts_manifest_identity(monkeypatch, prefixed):
    digest = 'a' * 64
    item = {'source': 'ghcr.io/pku-asal/frrouting/frr:latest',
            'architecture': 'amd64', 'sha256': ('sha256:' if prefixed else '') + digest}
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{
        'Architecture': 'amd64', 'Id': 'sha256:' + 'b' * 64,
        'RepoDigests': ['ghcr.io/pku-asal/frrouting/frr@sha256:' + digest]}])
    assert preflight.check_image(item)['pinned']
    item['sha256'] = 'sha256:' + 'c' * 64
    with pytest.raises(ValueError, match='digest'):
        preflight.check_image(item)


def test_manifest_digest_does_not_bypass_architecture_check(monkeypatch):
    digest = 'sha256:' + 'a' * 64
    monkeypatch.setattr(preflight, 'docker_json', lambda *args: [{
        'Architecture': 'arm64', 'Id': digest, 'RepoDigests': ['registry/image@' + digest]}])
    with pytest.raises(ValueError, match='architecture'):
        preflight.check_image({'source': 'registry/image:latest', 'architecture': 'amd64', 'sha256': digest})


def test_inventory_pins_exact_immutable_hcl_image_sources():
    import re
    catalog = preflight.load_catalog()
    for name, plan in catalog.items():
        sources = {}
        for hcl in (Path('campaigns/scenarios') / name / 'sysbox').rglob('*.hcl'):
            blocks = re.findall(r'^resource "sysbox_image" "([^"]+)" \{\n(.*?)^\}',
                                hcl.read_text(), re.M | re.S)
            for resource, body in blocks:
                source = re.search(r'^\s*source\s*=\s*"([^"]+)"', body, re.M)
                if source and '${' not in source[1]:
                    sources[resource] = source[1]
        for image in plan.get('images', []):
            if image['resource'] in sources:
                assert image['source'] == sources[image['resource']], (name, image['resource'])


def test_local_inventory_supplements_without_overriding_public(tmp_path, monkeypatch):
    public = tmp_path / 'inventory.json'
    public.write_text(json.dumps({'public': {'images': []}}))
    monkeypatch.setattr(preflight, 'CATALOG', public)
    assert set(preflight.load_catalog()) == {'public'}
    local = public.with_suffix('.local.json')
    local.write_text(json.dumps({'private': {'images': []}}))
    assert set(preflight.load_catalog()) == {'public', 'private'}
    local.write_text(json.dumps({'public': {'images': []}}))
    with pytest.raises(ValueError, match='must not override'):
        preflight.load_catalog()


def test_local_inventory_rejects_nonobject(tmp_path, monkeypatch):
    public = tmp_path / 'inventory.json'
    public.write_text('{}')
    monkeypatch.setattr(preflight, 'CATALOG', public)
    public.with_suffix('.local.json').write_text('[]')
    with pytest.raises(ValueError, match='must be an object'):
        preflight.load_catalog()
