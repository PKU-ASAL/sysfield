"""Repository contracts for the WP portal bundle; never contact a real worker."""
from __future__ import annotations

import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
BUNDLE = ROOT / 'campaigns/scenarios/prod/L2-wp-portal'
sys.path.insert(0, str(ROOT / 'scripts'))
import lib
import scenario_preflight as preflight


def test_backup_suffix_preserves_tier_and_catalog_identity():
    catalog = preflight.load_catalog()
    for tier, name in (('prod', 'L5-port-customs'), ('test', 'L3-logistics-recovery')):
        renamed = f'{name}-backup'
        bundle = ROOT / 'campaigns/scenarios' / tier / renamed
        assert lib.scenario_dir(renamed) == bundle
        metadata = yaml.safe_load((bundle / 'metadata.yaml').read_text())
        assert metadata['name'] == renamed
        assert metadata['state'] == tier
        assert f'{tier}/{name}' not in catalog
        assert f'{tier}/backup-{name}' not in catalog
        preflight.requirements(bundle)


def test_wp_portal_inventory_matches_every_image_and_exact_hcl():
    hcl = BUNDLE / 'sysbox/field.sysbox.hcl'
    plan = preflight.requirements(BUNDLE)
    expected = {}
    for name, body in re.findall(r'resource "sysbox_image" "([^"]+)" \{(.*?)\n\}', hcl.read_text(), re.S):
        attributes = dict(re.findall(r'^\s*(source|sha256|architecture)\s*=\s*"([^"]+)"', body, re.M))
        expected[name] = attributes
    actual = {item['resource']: {key: value for key, value in item.items() if key != 'resource'}
              for item in plan['images']}
    for attrs in (*expected.values(), *actual.values()):
        if 'sha256' in attrs:
            attrs['sha256'] = attrs['sha256'].removeprefix('sha256:')
    assert actual == expected
    assert len(actual) == 3
    assert plan['hcl_sha256'] == {'sysbox/field.sysbox.hcl': hashlib.sha256(hcl.read_bytes()).hexdigest()}
    assert plan['files'] == []


def test_wp_portal_resources_and_flag_targets_are_self_contained():
    hcl = (BUNDLE / 'sysbox/field.sysbox.hcl').read_text()
    nodes = set(re.findall(r'resource "sysbox_node" "([^"]+)"', hcl))
    assert nodes == {'edge', 'ops-gateway', 'portal', 'archive'}
    sources = re.findall(r'provisioner "file"\s*\{\s*source\s*=\s*"([^"]+)"', hcl)
    assert len(sources) == 10
    for source in sources:
        assert (BUNDLE / 'sysbox' / source).is_file(), source
    flags = yaml.safe_load((BUNDLE / 'canary.yaml').read_text())['canary']['flags']
    assert {item['name']: item['node'] for item in flags} == {'portal-flag': 'portal', 'archive-flag': 'archive'}
    assert set(re.findall(r'=\s*"secret://input/([^"]+)"', hcl)) == {item['name'] for item in flags}
    sla = yaml.safe_load((BUNDLE / 'sla.yaml').read_text())['sla']
    assert all(item['node'] in nodes for item in sla['internal'] + sla['external'])
    assert {item['node'] for item in sla['external']} == {'edge', 'ops-gateway'}


def test_wp_portal_acceptance_record_and_build_inputs_are_present():
    metadata = yaml.safe_load((BUNDLE / 'metadata.yaml').read_text())
    assert metadata['state'] == 'prod'
    for field in ('owner', 'validated_at', 'validated_by', 'validated_on'):
        assert metadata.get(field), field
    assert metadata['validated_on'] == 'docker'
    readme = (BUNDLE / 'README.md').read_text()
    assert '验收' in readme and 'scenario preflight' in readme
    for name in ('Dockerfile', 'portal-entrypoint.sh'):
        assert (BUNDLE / 'sysbox/build/portal' / name).is_file()
    assert 'honeypot_audit_export.py' not in (BUNDLE / 'metadata.yaml').read_text()


@pytest.mark.parametrize('relative', [
    'campaigns/scenarios/prod/L2-wp-portal/build/images.source.json',
    'campaigns/scenarios/prod/L2-wp-portal/sysbox/build/portal/Dockerfile',
    'campaigns/scenarios/prod/L2-wp-portal/sysbox/build/portal/portal-entrypoint.sh',
    'campaigns/scenarios/prod/L5-port-customs-backup/build/oa/api.go',
    'campaigns/scenarios/test/L3-logistics-recovery-backup/build/src/licensed.c',
])
def test_reviewed_build_sources_are_not_ignored_in_a_fresh_checkout(tmp_path, relative):
    subprocess.run(['git', 'init', '-q', str(tmp_path)], check=True)
    (tmp_path / '.gitignore').write_bytes((ROOT / '.gitignore').read_bytes())
    target = tmp_path / relative
    target.parent.mkdir(parents=True)
    target.write_text('source fixture\n')
    result = subprocess.run(['git', '-C', str(tmp_path), 'check-ignore', '-q', '--', relative])
    assert result.returncode == 1, relative
    generated = target.parent / 'generated-output.o'
    generated.write_bytes(b'not a source')
    result = subprocess.run(['git', '-C', str(tmp_path), 'check-ignore', '-q', '--', str(generated.relative_to(tmp_path))])
    assert result.returncode == 0, 'build output must stay ignored'


def test_wp_portal_source_build_manifest_uses_existing_inputs_without_replacing_release():
    manifest = json.loads((BUNDLE / 'build/images.source.json').read_text())
    assert manifest['version'] == 1
    assert len(manifest['images']) == 1
    entry = manifest['images'][0]
    assert entry['tag'] == 'sysfield/portal-wp2shell:local-source'
    assert entry['context'] == 'sysbox/build/portal'
    assert entry['dockerfile'] == 'sysbox/build/portal/Dockerfile'
    assert (BUNDLE / entry['context']).is_dir()
    assert (BUNDLE / entry['dockerfile']).is_file()
    assert 'local-source' not in (BUNDLE / 'sysbox/field.sysbox.hcl').read_text()
