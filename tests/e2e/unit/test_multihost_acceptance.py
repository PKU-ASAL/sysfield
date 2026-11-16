import copy
import pytest
from tests.e2e.suites.multihost_acceptance import assess


def evidence():
    return {
        'run_id': 'e2e-worker-127407b5a38a',
        'commit': 'a' * 40,
        'workers': [
            {'name': name, 'host_identity': host, 'agent_id': agent,
             'boot_id': boot, 'checks': {key: 'passed' for key in (
                 'docker_container', 'sysbox_registration', 'wireguard_handshake',
                 'inventory', 'tetragon_reader', 'attributed_event',
                 'environment_placement', 'resource_cleanup')}}
            for name, host, agent, boot in [('worker-a', 'host-a', 'agent-a', 'boot-a'),
                                           ('worker-b', 'host-b', 'agent-b', 'boot-b')]
        ],
        'checks': {key: 'passed' for key in (
            'campaign_team_creation', 'scenario_import', 'flag_submission',
            'a_leaderboard', 'b_deduction', 'observation_read', 'archive',
            'export_integrity', 'access_revocation', 'cleanup_inventory')},
    }


def test_complete_evidence_can_be_accepted():
    assert assess(evidence()) == {'accepted': True, 'issues': []}


@pytest.mark.parametrize('state', ['skipped', 'pending', 'failed', True, None])
def test_non_pass_is_never_success(state):
    value = evidence()
    value['workers'][1]['checks']['tetragon_reader'] = state
    assert not assess(value)['accepted']


def test_same_host_cannot_claim_two_workers():
    value = evidence()
    value['workers'][1]['host_identity'] = 'host-a'
    assert not assess(value)['accepted']


def test_missing_export_or_cleanup_blocks_acceptance():
    for key in ['export_integrity', 'cleanup_inventory']:
        value = evidence()
        del value['checks'][key]
        assert not assess(value)['accepted']


def test_does_not_mutate_evidence_or_echo_arbitrary_values():
    value = evidence()
    value['workers'][0]['checks']['inventory'] = 'private detail'
    before = copy.deepcopy(value)
    result = assess(value)
    assert value == before
    assert 'private detail' not in str(result)


def test_malformed_evidence_is_rejected():
    for value in [None, [], {}, {'workers': 'wrong'}]:
        assert not assess(value)['accepted']
