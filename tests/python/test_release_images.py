from pathlib import Path
import yaml
ROOT=Path(__file__).resolve().parents[2]


def test_backend_and_web_allow_immutable_release_images():
    services=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())['services']
    backends=('api','access','gateway','observation-consumer','process-exporter','resource-exporter','sla-collector')
    for name in backends:
        assert services[name]['image'].startswith('${SYSFIELD_IMAGE:-'), name
        assert services[name]['build']['dockerfile']=='deploy/images/sysfield.Dockerfile'
    assert services['web']['image'].startswith('${SYSFIELD_WEB_IMAGE:-')
    assert services['sysbox-api']['image']==services['sysbox-agent']['image']


def test_role_service_names_preserve_existing_binaries_and_volumes():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    services = config['services']
    mapping = {
        'access': 'sysfield-access',
        'gateway': 'sysfield-gateway',
        'observation-consumer': 'sysfield-observation-consumer',
        'archive-worker': 'sysfield-archive-worker',
        'process-exporter': 'process-exporter',
    }
    assert 'api' in services and 'sysfield-match' not in services
    for service, binary in mapping.items():
        assert services[service]['entrypoint'] == [binary]
    assert 'sysfield-pg' in config['volumes']
    assert 'sysfield-service-tokens' in config['volumes']
    assert services['gateway']['environment']['SYSFIELD_GATEWAY_SYSFIELD_URL'] == 'http://api:39880'
