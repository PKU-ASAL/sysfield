"""Real-stack tests must follow the same public authentication contract as the UI."""
from pathlib import Path
import json
from tests.e2e.harness.api import APIClient
from tests.e2e.harness.campaign import CompetitionFlow, CampaignFixture, Team
from tests.e2e.harness.report import Report
from tests.e2e.unit.test_flow import FakeTransport, lifecycle_handler, make_scenario


def test_real_suites_do_not_call_removed_join_token_endpoint():
    root = Path(__file__).resolve().parents[1]
    for path in root.glob('test_*.py'):
        assert '/join-token' not in path.read_text(), f'{path.name} calls a removed endpoint'


def test_pairings_use_generated_team_ids_not_csv_labels(tmp_path):
    make_scenario(tmp_path)
    transport = FakeTransport()
    base = lifecycle_handler()
    pairings = []
    def handler(method, url, headers, body):
        response = base(method, url, headers, body)
        if method == 'POST' and url.endswith('/teams'):
            payload = response.json()
            payload['team_id'] = 'generated-' + payload['team_id']
            response.body = json.dumps(payload).encode()
        if method == 'POST' and url.endswith('/matches'):
            pairings.append(json.loads(body))
        return response
    transport.handler = handler
    fixture = CampaignFixture(campaign_id='pairing', name='Pairing', mode='adversarial',
                              teams=[Team('red', 'R'), Team('blue', 'B')],
                              scenarios=['test-L1-struts2-rce'], pairings=(('red', 'blue'),))
    flow = CompetitionFlow(APIClient('http://e2e', transport), Report(), fixture, scenario_root=tmp_path)
    flow.prepare()
    assert pairings[0]['red_team_id'] == 'generated-red'
    assert pairings[0]['blue_team_id'] == 'generated-blue'
