"""Check completeness of a runner's evidence summary, not its authenticity.

Only the trusted live runner may supply results. This function neither executes
checks nor proves that supplied observations happened on real infrastructure.
"""
import re

WORKER_CHECKS = (
    'docker_container', 'sysbox_registration', 'wireguard_handshake',
    'inventory', 'tetragon_reader', 'attributed_event',
    'environment_placement', 'resource_cleanup',
)
PLATFORM_CHECKS = (
    'campaign_team_creation', 'scenario_import', 'flag_submission',
    'a_leaderboard', 'b_deduction', 'observation_read', 'archive',
    'export_integrity', 'access_revocation', 'cleanup_inventory',
)


def assess(evidence, platform_checks=PLATFORM_CHECKS):
    issues = []
    if not isinstance(evidence, dict):
        return {'accepted': False, 'issues': ['invalid evidence object']}
    run_id = evidence.get('run_id')
    commit = evidence.get('commit')
    if not isinstance(run_id, str) or not re.fullmatch(r'e2e-worker-[0-9a-f]{12}', run_id):
        issues.append('invalid run identity')
    if not isinstance(commit, str) or not re.fullmatch(r'[0-9a-f]{40}', commit):
        issues.append('missing commit identity')
    workers = evidence.get('workers')
    if not isinstance(workers, list) or len(workers) != 2:
        issues.append('exactly two workers required')
        workers = []
    seen = {key: set() for key in ('name', 'host_identity', 'agent_id', 'boot_id')}
    for index, worker in enumerate(workers):
        if not isinstance(worker, dict):
            issues.append(f'worker {index}: invalid record')
            continue
        for key, values in seen.items():
            value = worker.get(key)
            if not isinstance(value, str) or not value or value in values:
                issues.append(f'worker {index}: missing or duplicate {key}')
            else:
                values.add(value)
        checks = worker.get('checks')
        for key in WORKER_CHECKS:
            if not isinstance(checks, dict) or checks.get(key) != 'passed':
                issues.append(f'worker {index}: {key} not passed')
    checks = evidence.get('checks')
    for key in platform_checks:
        if not isinstance(checks, dict) or checks.get(key) != 'passed':
            issues.append(f'platform: {key} not passed')
    return {'accepted': not issues, 'issues': issues}
