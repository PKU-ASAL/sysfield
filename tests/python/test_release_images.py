from pathlib import Path
import yaml
ROOT=Path(__file__).resolve().parents[2]


def test_backend_and_web_allow_immutable_release_images():
    services=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())['services']
    backends=('cyberfieldd','cyberfield-wg','cyberfield-gateway','cyberfield-obs','cyberfield-process-exporter','resource-exporter','sla-collector')
    for name in backends:
        assert services[name]['image'].startswith('${CYBERFIELD_IMAGE:-'), name
        assert services[name]['build']['dockerfile']=='deploy/images/cyberfield.Dockerfile'
    assert services['web']['image'].startswith('${CYBERFIELD_WEB_IMAGE:-')
    assert services['sysbox-api']['image']==services['sysbox-agent']['image']
