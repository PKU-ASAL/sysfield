from pathlib import Path
import yaml
ROOT=Path(__file__).resolve().parents[2]

def test_gateway_export_has_only_read_only_canonical_archive_access():
    gateway=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())['services']['cyberfield-gateway']
    assert gateway['environment']['CYBERFIELD_GATEWAY_ARCHIVE_ROOT']=='/data/campaigns'
    assert any(v.endswith(':/data/campaigns:ro') for v in gateway['volumes'])
    assert all('docker.sock' not in v and '/host/proc' not in v for v in gateway['volumes'])
    assert gateway['cap_drop']==['ALL']
    assert 'no-new-privileges:true' in gateway['security_opt']
