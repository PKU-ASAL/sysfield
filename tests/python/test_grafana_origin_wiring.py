from pathlib import Path
import yaml


def test_grafana_query_origin_and_public_fallback_reach_gateway():
    root = Path(__file__).resolve().parents[2]
    services = yaml.safe_load((root / 'deploy/compose.yaml').read_text())['services']
    env = services['gateway']['environment']
    assert env['SYSFIELD_AUTH_ORIGIN'] == '${SYSFIELD_AUTH_ORIGIN:-}'
    assert env['SYSFIELD_PUBLIC_URL'] == '${SYSFIELD_PUBLIC_URL:-http://127.0.0.1:39888}'
