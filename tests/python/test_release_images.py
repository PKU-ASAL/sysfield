from pathlib import Path
import yaml
ROOT=Path(__file__).resolve().parents[2]


def test_backend_and_web_allow_immutable_release_images():
    services=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())['services']
    backends=('api','access','gateway','observation-consumer','process-exporter','resource-exporter','sla-collector')
    for name in backends:
        assert services[name]['image'].startswith('${CYBERFIELD_IMAGE:-'), name
        assert services[name]['build']['dockerfile']=='deploy/images/cyberfield.Dockerfile'
    assert services['web']['image'].startswith('${CYBERFIELD_WEB_IMAGE:-')
    assert services['sysbox-api']['image']==services['sysbox-agent']['image']


def test_role_service_names_preserve_existing_binaries_and_volumes():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    services = config['services']
    mapping = {
        'access': 'cyberfield-wg',
        'gateway': 'cyberfield-gateway',
        'observation-consumer': 'cyberfield-obs',
        'archive-worker': 'cyberfield-archive',
        'process-exporter': 'process-exporter',
    }
    assert 'api' in services and 'cyberfieldd' not in services
    for service, binary in mapping.items():
        assert services[service]['entrypoint'] == [binary]
    assert 'cyberfield-pg' in config['volumes']
    assert 'cyberfield-service-tokens' in config['volumes']
    assert services['gateway']['environment']['CYBERFIELD_GATEWAY_CYBERFIELD_URL'] == 'http://api:39880'
