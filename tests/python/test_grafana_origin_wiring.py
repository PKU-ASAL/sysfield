from pathlib import Path
import yaml


def test_grafana_query_origin_and_public_fallback_reach_gateway():
    root = Path(__file__).resolve().parents[2]
    services = yaml.safe_load((root / 'deploy/compose.yaml').read_text())['services']
    env = services['gateway']['environment']
    assert env['SYSFIELD_AUTH_ORIGIN'] == '${SYSFIELD_AUTH_ORIGIN:?set the public browser origin}'
    assert 'SYSFIELD_PUBLIC_URL' not in env
