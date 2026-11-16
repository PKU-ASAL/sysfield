import hashlib
import importlib.util
from pathlib import Path
import pytest

spec = importlib.util.spec_from_file_location('worker_vm_plan', Path(__file__).resolve().parents[2] / 'scripts/worker_vm_plan.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

@pytest.fixture
def config(tmp_path):
    artifacts = {}
    for name in ('firecracker', 'kernel', 'rootfs'):
        p = tmp_path / name
        p.write_bytes(name.encode())
        artifacts[name] = {'path': str(p), 'sha256': hashlib.sha256(p.read_bytes()).hexdigest()}
    return {'schema_version': 1, 'run_id': 'worker-check-01', 'artifacts': artifacts,
            'workers': [{'id': 'worker-a', 'address': '192.0.2.2', 'mac': '02:00:00:00:00:01', 'vcpu': 2, 'memory_mib': 4096},
                        {'id': 'worker-b', 'address': '192.0.2.3', 'mac': '02:00:00:00:00:02', 'vcpu': 2, 'memory_mib': 4096}]}

def test_plan_is_read_only_and_does_not_claim_readiness(config, tmp_path):
    before = sorted(tmp_path.iterdir())
    report = module.inspect(config)
    assert sorted(tmp_path.iterdir()) == before
    assert report['status'] == 'artifacts_verified'
    assert report['runtime_verified'] is False
    assert len(report['workers']) == 2

@pytest.mark.parametrize('field', ['id', 'address', 'mac'])
def test_duplicate_worker_identity_rejected(config, field):
    config['workers'][1][field] = config['workers'][0][field]
    with pytest.raises(ValueError):
        module.inspect(config)

def test_wrong_digest_rejected(config):
    config['artifacts']['kernel']['sha256'] = '0' * 64
    with pytest.raises(ValueError):
        module.inspect(config)

def test_symlink_rejected(config, tmp_path):
    link = tmp_path / 'link'
    link.symlink_to(config['artifacts']['rootfs']['path'])
    config['artifacts']['rootfs']['path'] = str(link)
    with pytest.raises(ValueError):
        module.inspect(config)

@pytest.mark.parametrize('field,value', [('vcpu', 0), ('memory_mib', True), ('address','invalid'), ('mac','ff:ff:ff:ff:ff:ff')])
def test_invalid_worker_rejected(config, field, value):
    config['workers'][0][field] = value
    with pytest.raises(ValueError):
        module.inspect(config)

def test_unknown_fields_rejected(config):
    config['private_key'] = 'not-a-real-secret'
    with pytest.raises(ValueError):
        module.inspect(config)
