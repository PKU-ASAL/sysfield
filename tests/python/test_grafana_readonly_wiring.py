from pathlib import Path
import yaml


def test_grafana_explore_keeps_viewer_and_readonly_boundary():
    service = yaml.safe_load(Path('deploy/compose.yaml').read_text())['services']['grafana']
    env = service['environment']
    assert env['GF_USERS_VIEWERS_CAN_EDIT'] == 'true'
    assert env['GF_QUERY_HISTORY_ENABLED'] == 'false'
    assert env['GF_AUTH_ANONYMOUS_ENABLED'] == 'false'
    assert env['GF_AUTH_PROXY_ENABLED'] == 'true'
    assert env['GF_AUTH_PROXY_ENABLE_LOGIN_TOKEN'] == 'false'
    assert not service.get('ports'), 'Grafana must only be reachable through the authenticated gateway'
