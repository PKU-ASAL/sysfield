"""The process consumer's canonical and compressed roots must be sibling mounts."""
from pathlib import Path
import yaml

def test_process_archive_does_not_hide_compression_mount_under_readonly_parent():
    root = Path(__file__).resolve().parents[2]
    cfg = yaml.safe_load((root / 'deploy/compose.yaml').read_text())
    service = cfg['services']['cyberfield-process-exporter']
    mounts = [entry.rsplit(':', 2) for entry in service['volumes']]
    assert any(parts[-2:] == ['/data/campaigns', 'ro'] for parts in mounts)
    assert any(parts[-2:] == ['/data/archive', 'ro'] for parts in mounts)
    assert not any(parts[-2:] == ['/data', 'ro'] for parts in mounts)
    assert service['environment']['CYBERFIELD_OBS_DIR'] == '/data/campaigns'
