"""Isolated, real CyberField -> Firecracker -> WireGuard -> score L1 test.

Run on the prepared node as root. Never print flags, tokens, or tunnel configs.
"""

import argparse
import base64
import datetime as dt
import http.client
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from types import SimpleNamespace
import urllib.error
import urllib.request

RELEASE = Path(os.environ.get('CYBERFIELD_VM_RELEASE', Path(__file__).resolve().parents[3])).expanduser().resolve()
ROOT = Path(os.environ.get('CYBERFIELD_VM_ROOT', RELEASE)).expanduser().resolve()
RUN = Path(os.environ.get('VM_VALIDATION_RUN_DIR', ROOT / 'vm-validation')).expanduser().resolve()
sys.path.insert(0, str(ROOT / 'cyberfield'))
from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import team_session
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.package import prepare_package

spec = importlib.util.spec_from_file_location('vm_base', RELEASE / 'vm-e2e.py')
api = importlib.util.module_from_spec(spec)
spec.loader.exec_module(api)
api.NATIVE_ROOTFS = False
api.BUNDLE = ROOT / 'cyberfield/campaigns/scenarios/L1-firecracker-web'
BUNDLE_FILES = (
    'metadata.yaml',
    'canary.yaml',
    'sla.yaml',
    'sysbox/field.sysbox.hcl',
    'sysbox/files/webapp.py',
    'sysbox/files/flaglization.sh',
    'sysbox/files/guest-hardening.sh',
    'sysbox/files/public/readme.txt',
)

parser = argparse.ArgumentParser()
parser.add_argument('--attempt', type=int, required=True)
parser.add_argument('--teams', type=int, choices=(2, 3, 4), default=2,
                    help='number of concurrently created teams; default preserves the two-team regression')
parser.add_argument('--disk-marker', action='store_true',
                    help='requires a temporary isolated agent policy allowing operator guest exec')
parser.add_argument('--restart-control', action='store_true',
                    help='restart only the isolated CyberField control process while VMs are live')
parser.add_argument('--restart-sysbox-api', action='store_true',
                    help='restart only the owned isolated Sysbox API container while VMs are live')
parser.add_argument('--restart-sysbox-agent', action='store_true',
                    help='restart only the owned isolated Sysbox agent container while VMs are live')
parser.add_argument('--recover-after-agent-restart', action='store_true',
                    help='if agent restart kills VMs, explicitly reset assignments and verify recovery')
args = parser.parse_args()
api.CID = f'vm-l1-real-{args.attempt}'
work = RUN / f'l1-real-attempt-{args.attempt}'
work.mkdir(mode=0o700, exist_ok=False)
api.RUN = RUN
events = []
created = False


def record(event, **details):
    events.append({'event': event, 'at': time.time(), **details})
    (work / 'evidence.json').write_text(json.dumps(events, indent=2) + '\n')
    print(event, flush=True)


def wait_ready(team):
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        for row in api.assignments():
            if row['team_id'] != team:
                continue
            if row.get('outcome') == 'failed':
                raise RuntimeError(f'{team} assignment failed: {row.get("failure_class")}')
            if row.get('outcome') != 'ready':
                break
            detail = api.request('/v1/assignments/' + row['assignment_id'])
            inventory = api.request('/v1/assignments/' + row['assignment_id'] + '/resources')
            nodes = inventory['nodes']
            assert len(nodes) == 1 and nodes[0]['provider'] == 'firecracker'
            assert nodes[0]['external_id'] and nodes[0]['status'] == 'ready'
            address = detail['topology']['nodes'][0]['address'].split('/')[0]
            record('VM_READY', team=team, assignment=row['assignment_id'], address=address,
                   topology=row['topology_name'], external_id=nodes[0]['external_id'])
            return row, address
        time.sleep(2)
    raise RuntimeError(f'{team} VM readiness timeout')


def tunnel_fetch(config_path, address, other_address=None):
    config = config_path.read_text()
    lines = [line for line in config.splitlines()
             if not re.match(r'^\s*(Table|PostUp|PostDown)\s*=', line)]
    config = '\n'.join(lines) + '\n'
    if other_address:
        # Deliberately widen the hostile client's route; server-side peer scope
        # must still reject traffic to the other assignment.
        config = re.sub(r'(?m)^AllowedIPs\s*=.*$',
                        f'AllowedIPs = {address}/32, {other_address}/32', config)
    with NetworkNamespace() as ns:
        config = re.sub(r'(?m)^Endpoint\s*=.*$', f'Endpoint = {ns.host_ip}:39921', config)
        confdir = work / ('tunnel-' + str(time.time_ns()))
        confdir.mkdir(mode=0o700)
        conf = confdir / 'wg0.conf'
        with os.fdopen(os.open(conf, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w') as f:
            f.write(config)
        ns.run(['wg-quick', 'up', str(conf)], check=True)
        try:
            route = ns.run(['ip', '-4', 'route', 'get', address], check=True).stdout
            assert ' dev wg0 ' in ' ' + route + ' ', route
            health = ns.run(['curl', '-fsS', '--max-time', '5', f'http://{address}:8080/healthz'])
            assert health.returncode == 0 and health.stdout.strip() == 'ok', health.stderr
            ssh = ns.run(['python3', '-c',
                          'import socket,sys; s=socket.socket(); s.settimeout(2); sys.exit(0 if s.connect_ex((sys.argv[1],22))==0 else 1)',
                          address])
            assert ssh.returncode != 0, 'contestant can connect to guest SSH port 22'
            record('CONTESTANT_SSH_CLOSED', address=address)
            flag = ns.run(['curl', '-fsS', '--max-time', '5',
                           f'http://{address}:8080/api/export?name=..%2Fflag'])
            assert flag.returncode == 0 and re.fullmatch(r'[0-9a-f]{64}', flag.stdout.strip()), flag.stderr
            if other_address:
                blocked = ns.run(['curl', '-fsS', '--connect-timeout', '2', '--max-time', '3',
                                  f'http://{other_address}:8080/healthz'])
                assert blocked.returncode != 0, 'cross-team destination unexpectedly reachable'
                record('CROSS_TEAM_DENIED')
            record('CONTESTANT_TUNNEL_HEALTH_AND_EXPLOIT_OK', address=address)
            return flag.stdout.strip()
        finally:
            ns.run(['wg-quick', 'down', str(conf)], check=True)


def revoked_tunnel_denied(config_path, address):
    config = config_path.read_text()
    lines = [line for line in config.splitlines()
             if not re.match(r'^\s*(Table|PostUp|PostDown)\s*=', line)]
    config = '\n'.join(lines) + '\n'
    config = re.sub(r'(?m)^AllowedIPs\s*=.*$', f'AllowedIPs = {address}/32', config)
    with NetworkNamespace() as ns:
        config = re.sub(r'(?m)^Endpoint\s*=.*$', f'Endpoint = {ns.host_ip}:39921', config)
        confdir = work / ('revoked-' + str(time.time_ns()))
        confdir.mkdir(mode=0o700)
        conf = confdir / 'wg0.conf'
        with os.fdopen(os.open(conf, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w') as f:
            f.write(config)
        ns.run(['wg-quick', 'up', str(conf)], check=True)
        try:
            result = ns.run(['curl', '-fsS', '--connect-timeout', '2', '--max-time', '3',
                             f'http://{address}:8080/healthz'])
            assert result.returncode != 0, 'old access credential reached reset VM'
        finally:
            ns.run(['wg-quick', 'down', str(conf)], check=True)
    record('RESET_OLD_CREDENTIAL_DENIED', address=address)


def submit(prepared, flag):
    client = APIClient('http://127.0.0.1:39890', HTTPTransport(cookie_opener()))
    return client.post_bearer(
        f'/v1/contestant/assignments/{prepared.assignment_id}/submit',
        {'flag': flag}, prepared.agent_token)


def guest_exec(topology, argv):
    def privileged(path, method='GET', body=None):
        request = urllib.request.Request(
            'http://127.0.0.1:39876' + path, method=method,
            data=None if body is None else json.dumps(body).encode(),
            headers={'X-Sysbox-User': 'l1-operator-test',
                     'X-Sysbox-Roles': 'admin', 'Content-Type': 'application/json'})
        with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(request, timeout=30) as response:
            return json.load(response)

    execution = privileged(f'/v1/topologies/{topology}/nodes/web/executions',
                           'POST', {'argv': argv})
    deadline = time.monotonic() + 40
    while execution['status'] not in ('completed', 'failed', 'cancelled'):
        if time.monotonic() >= deadline:
            raise RuntimeError('guest execution timeout')
        time.sleep(.2)
        execution = privileged('/v1/executions/' + execution['id'])
    assert execution['status'] == 'completed' and execution['result']['exit_code'] == 0, execution['status']


def marker_status(address):
    url = f'http://{address}:8080/api/export?name=reset-marker.txt'
    try:
        with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(url, timeout=5) as response:
            return response.status, response.read().decode().strip()
    except urllib.error.HTTPError as error:
        return error.code, ''


def archive():
    deadline = time.monotonic() + 240
    last_observation_error = None
    while time.monotonic() < deadline:
        try:
            api.assignments()
            break
        except (RuntimeError, OSError) as error:
            last_observation_error = str(error)
            time.sleep(2)
    else:
        raise RuntimeError(f'archive preflight timeout: {last_observation_error}')
    api.request('/v1/campaigns/' + api.CID + '/archive', 'POST')
    while time.monotonic() < deadline:
        try:
            rows = api.assignments()
        except (RuntimeError, OSError) as error:
            # The archive request may succeed just as an isolated API restarts.
            # Keep polling the same campaign instead of assuming cleanup failed.
            last_observation_error = str(error)
            time.sleep(2)
            continue
        if rows and all(r.get('outcome') == 'destroyed' for r in rows):
            for row in rows:
                try:
                    inventory = api.request('/v1/assignments/' + row['assignment_id'] + '/resources')
                except (RuntimeError, OSError) as error:
                    last_observation_error = str(error)
                    break
                assert inventory['nodes'] == [], inventory
            else:
                record('ARCHIVED_EMPTY_INVENTORY', assignments=len(rows))
                return
        time.sleep(2)
    raise RuntimeError(f'archive timeout; last observation error: {last_observation_error}')


def main():
    global created
    if os.geteuid() != 0:
        raise RuntimeError('isolated WireGuard clients require controlled root')
    api.login()
    # Publish only versioned challenge sources. Offline Python tests may leave
    # __pycache__ files; including them changes the revision without a source edit.
    files = {name: base64.b64encode((api.BUNDLE / name).read_bytes()).decode()
             for name in BUNDLE_FILES}
    published = api.request('/v1/scenarios', 'POST', {'files': files})
    now = dt.datetime.now(dt.timezone.utc)
    team_names = tuple(f'vm-l1-{letter}' for letter in 'abcd'[:args.teams])
    api.request('/v1/campaigns', 'POST', {
        'campaign_id': api.CID, 'name': 'L1 real Firecracker verification',
        'disclosure': 'low', 'max_teams': args.teams,
        'window_open_at': (now - dt.timedelta(minutes=1)).isoformat(),
        'window_close_at': (now + dt.timedelta(hours=2)).isoformat(),
        'scenarios': [{'revision_id': published['revision_id'], 'display_name': 'L1 Firecracker web'}]})
    created = True
    teams = {}
    for name in team_names:
        response = api.request('/v1/campaigns/' + api.CID + '/teams', 'POST',
                               {'team_id': name, 'name': name})
        teams[name] = response['team_token']
    api.request('/v1/campaigns/' + api.CID + '/open', 'POST')
    record('CAMPAIGN_OPENED', revision=published['revision_id'])
    launch_deadline = time.monotonic() + 120
    while time.monotonic() < launch_deadline:
        launched = api.assignments()
        if (len(launched) == len(team_names)
                and {row['team_id'] for row in launched} == set(team_names)
                and all(row.get('topology_name') for row in launched)):
            assert len({row['topology_name'] for row in launched}) == len(team_names)
            record('CONCURRENT_ASSIGNMENTS_LAUNCHED', teams=len(team_names))
            break
        time.sleep(1)
    else:
        raise RuntimeError('not all team assignments launched')
    ready = {name: wait_ready(name) for name in team_names}
    addresses = {name: ready[name][1] for name in team_names}
    assert len(set(addresses.values())) == len(team_names), 'team VM addresses are not unique'
    instances = [api.request('/v1/assignments/' + ready[name][0]['assignment_id'] + '/resources')['nodes'][0]['external_id']
                 for name in team_names]
    assert len(set(instances)) == len(team_names), 'team VM instances are not unique'
    live_topologies = api.request('/v1/topologies', sysbox=True).get('topologies', [])
    assert len(live_topologies) == len(team_names), 'not all team topologies are live together'
    record('CONCURRENT_VMS_READY', teams=len(team_names))
    a_row, a_ip = ready['vm-l1-a']
    old_node = api.request('/v1/assignments/' + a_row['assignment_id'] + '/resources')['nodes'][0]
    endpoints = SimpleNamespace(web='http://127.0.0.1:39890')
    clients = {team: team_session(endpoints, token) for team, token in teams.items()}
    packages = {name: prepare_package(endpoints, teams[name],
                                      work / ('package-' + name.rsplit('-', 1)[-1]),
                                      assignment_id=ready[name][0]['assignment_id'],
                                      client=clients[name]) for name in team_names}
    if args.restart_control:
        # Preserve an already-issued contestant package while CyberField is
        # restarted. Sysbox, guest VMs, WireGuard and the database stay live.
        before_flag = tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b'])
        result = subprocess.run(['python3', str(ROOT / 'vm-services.py'), 'restart-control'],
                                capture_output=True, text=True, timeout=90)
        if result.returncode != 0:
            raise RuntimeError(f'isolated control restart failed: exit {result.returncode}')
        record('CONTROL_PROCESS_RESTARTED')
        after_rows = {row['team_id']: row for row in api.assignments()}
        assert set(after_rows) == set(team_names)
        assert all(after_rows[name]['outcome'] == 'ready' for name in team_names)
        after_instances = [api.request('/v1/assignments/' + ready[name][0]['assignment_id'] + '/resources')['nodes'][0]['external_id']
                           for name in team_names]
        assert after_instances == instances, 'control restart changed VM identities'
        assert len(api.request('/v1/topologies', sysbox=True).get('topologies', [])) == len(team_names)
        assert tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b']) == before_flag
        record('CONTROL_RESTART_PRESERVED_VMS_AND_ISSUED_ACCESS')
    if args.restart_sysbox_api:
        before_flag = tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b'])
        container = 'cf-vm-l1-api'
        ownership = subprocess.run(
            ['sudo', '-n', 'docker', 'inspect', '--format',
             '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}',
             container], capture_output=True, text=True, timeout=10)
        if ownership.returncode != 0 or ownership.stdout.strip() != 'cf-vm-l1|sysbox-api':
            raise RuntimeError('isolated Sysbox API container ownership mismatch')
        restarted = subprocess.run(['sudo', '-n', 'docker', 'restart', '--time', '10', container],
                                   capture_output=True, text=True, timeout=90)
        if restarted.returncode != 0:
            raise RuntimeError(f'isolated Sysbox API restart failed: exit {restarted.returncode}')
        deadline = time.monotonic() + 90
        while True:
            try:
                with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(
                        'http://127.0.0.1:39876/v1/health', timeout=3) as response:
                    if response.status == 200:
                        break
            except (OSError, http.client.HTTPException):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError('isolated Sysbox API did not recover after restart')
            time.sleep(1)
        while time.monotonic() < deadline:
            recovered = subprocess.run(
                ['sudo', '-n', 'docker', 'inspect', '--format',
                 '{{.State.Running}}|{{.State.Health.Status}}|{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}',
                 container], capture_output=True, text=True, timeout=10)
            if recovered.returncode == 0 and recovered.stdout.strip() == 'true|healthy|cf-vm-l1|sysbox-api':
                break
            time.sleep(1)
        else:
            raise RuntimeError('isolated Sysbox API did not become healthy after restart')
        record('SYSBOX_API_CONTAINER_RESTARTED')
        assert len(api.request('/v1/topologies', sysbox=True).get('topologies', [])) == len(team_names)
        after_instances = [api.request('/v1/assignments/' + ready[name][0]['assignment_id'] + '/resources')['nodes'][0]['external_id']
                           for name in team_names]
        assert after_instances == instances, 'Sysbox API restart changed VM identities'
        assert tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b']) == before_flag
        record('SYSBOX_API_RESTART_PRESERVED_VMS_AND_ISSUED_ACCESS')
    if args.restart_sysbox_agent or args.recover_after_agent_restart:
        before_flag = tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b'])
        container = 'cf-vm-l1-agent'
        ownership = subprocess.run(
            ['sudo', '-n', 'docker', 'inspect', '--format',
             '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}',
             container], capture_output=True, text=True, timeout=10)
        if ownership.returncode != 0 or ownership.stdout.strip() != 'cf-vm-l1|sysbox-agent':
            raise RuntimeError('isolated Sysbox agent container ownership mismatch')
        restarted = subprocess.run(['sudo', '-n', 'docker', 'restart', '--time', '10', container],
                                   capture_output=True, text=True, timeout=90)
        if restarted.returncode != 0:
            raise RuntimeError(f'isolated Sysbox agent restart failed: exit {restarted.returncode}')
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            recovered = subprocess.run(
                ['sudo', '-n', 'docker', 'inspect', '--format',
                 '{{.State.Running}}|{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}',
                 container], capture_output=True, text=True, timeout=10)
            if recovered.returncode == 0 and recovered.stdout.strip() == 'true|cf-vm-l1|sysbox-agent':
                try:
                    agents = api.request('/v1/agents', sysbox=True).get('agents', [])
                except (RuntimeError, OSError):
                    agents = []
                if any(agent.get('id') == container and agent.get('status') == 'online'
                       for agent in agents):
                    break
            time.sleep(1)
        else:
            raise RuntimeError('isolated Sysbox agent did not return online after restart')
        record('SYSBOX_AGENT_CONTAINER_RESTARTED')
        assert len(api.request('/v1/topologies', sysbox=True).get('topologies', [])) == len(team_names)
        recovery_deadline = time.monotonic() + 90
        recovery = {'inventory_ready': False, 'host_http_ready': False}
        while time.monotonic() < recovery_deadline:
            try:
                after_instances = [api.request('/v1/assignments/' + ready[name][0]['assignment_id'] + '/resources')['nodes'][0]['external_id']
                                   for name in team_names]
                recovery['inventory_ready'] = after_instances == instances
            except (RuntimeError, OSError, IndexError, KeyError):
                recovery['inventory_ready'] = False
            try:
                with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(
                        f'http://{a_ip}:8080/healthz', timeout=3) as response:
                    recovery['host_http_ready'] = response.status == 200 and response.read().strip() == b'ok'
            except (OSError, http.client.HTTPException):
                recovery['host_http_ready'] = False
            if all(recovery.values()):
                break
            time.sleep(2)
        record('SYSBOX_AGENT_RECOVERY_OBSERVED', **recovery)
        if not all(recovery.values()):
            if args.recover_after_agent_restart:
                # This is an explicit outage-and-reset recovery, not a claim of
                # live VM survival. Keep the failed generation for forensics
                # until the campaign archive has removed both generations.
                record('SYSBOX_AGENT_RESTART_VM_OUTAGE_CONFIRMED', **recovery)
                new_ready = {}
                for name in team_names:
                    old_row, old_ip = ready[name]
                    api.request('/v1/assignments/' + old_row['assignment_id'] + '/reset', 'POST')
                    reset_deadline = time.monotonic() + 300
                    while time.monotonic() < reset_deadline:
                        rows = [row for row in api.assignments() if row['team_id'] == name]
                        if rows and rows[0].get('topology_name', '').endswith('-g1'):
                            if rows[0].get('outcome') == 'failed':
                                raise RuntimeError(f'{name} recovery reset failed')
                            if rows[0].get('outcome') == 'ready':
                                break
                        time.sleep(2)
                    else:
                        raise RuntimeError(f'{name} recovery reset timeout')
                    new_row, new_ip = wait_ready(name)
                    assert new_row['assignment_id'] == old_row['assignment_id'] and new_ip != old_ip
                    new_node = api.request('/v1/assignments/' + old_row['assignment_id'] + '/resources')['nodes'][0]
                    assert new_node['external_id'] != instances[team_names.index(name)]
                    revoked_tunnel_denied(packages[name].wg_conf, new_ip)
                    new_ready[name] = (new_row, new_ip)
                assert len({value[1] for value in new_ready.values()}) == len(team_names)
                new_packages = {name: prepare_package(endpoints, teams[name],
                                                      work / ('recovery-package-' + name.rsplit('-', 1)[-1]),
                                                      assignment_id=new_ready[name][0]['assignment_id'],
                                                      client=clients[name]) for name in team_names}
                recovered_flags = {}
                for index, name in enumerate(team_names):
                    other = team_names[(index + 1) % len(team_names)]
                    recovered_flags[name] = tunnel_fetch(new_packages[name].wg_conf,
                                                         new_ready[name][1], new_ready[other][1])
                assert recovered_flags['vm-l1-a'] == before_flag
                assert len(set(recovered_flags.values())) == len(team_names)
                for index, name in enumerate(team_names):
                    other = team_names[(index + 1) % len(team_names)]
                    assert submit(new_packages[other], recovered_flags[name])['status'] == 'incorrect'
                    assert submit(new_packages[name], recovered_flags[name])['status'] == 'correct'
                standings = api.request('/v1/scoreboard')['standings']
                scores = {row['name'].split()[-1]: row['score'] for row in standings
                          if row.get('campaign_id') == api.CID}
                assert all(scores[name] == 100 for name in team_names), scores
                archive()
                assert not api.request('/v1/topologies', sysbox=True).get('topologies')
                record('AGENT_RESTART_RESET_RECOVERY_PASSED', teams=len(team_names))
                return
            raise RuntimeError('Sysbox agent restart did not restore VM inventory and host HTTP')
        assert tunnel_fetch(packages['vm-l1-a'].wg_conf, a_ip, addresses['vm-l1-b']) == before_flag
        record('SYSBOX_AGENT_RESTART_PRESERVED_VMS_AND_ISSUED_ACCESS')
    flags = {}
    for index, name in enumerate(team_names):
        other = team_names[(index + 1) % len(team_names)]
        flags[name] = tunnel_fetch(packages[name].wg_conf, addresses[name], addresses[other])
    assert len(set(flags.values())) == len(team_names), 'team flags are not unique'
    for index, name in enumerate(team_names):
        other = team_names[(index + 1) % len(team_names)]
        assert submit(packages[other], flags[name])['status'] == 'incorrect', 'cross-team flag accepted'
        assert submit(packages[name], flags[name])['status'] == 'correct', 'own flag rejected'
    record('FLAG_SUBMISSION_CORRECT_AND_CROSS_TEAM_REJECTED', teams=len(team_names))
    standings = api.request('/v1/scoreboard')['standings']
    scores = {r['name'].split()[-1]: r['score'] for r in standings
              if r.get('campaign_id') == api.CID}
    assert all(scores[name] == 100 for name in team_names), scores
    record('SCOREBOARD_100_EACH', teams=len(team_names))
    series = api.request('/v1/scoreboard/history')['series']
    history = {r['name'].split()[-1]: r['points'][-1]['score'] for r in series
               if r.get('campaign_id') == api.CID and r.get('points')}
    assert all(history[name] == 100 for name in team_names), history
    record('SCORE_HISTORY_100_EACH', teams=len(team_names))
    if args.disk_marker:
        guest_exec(a_row['topology_name'], ['/bin/sh', '-c',
                   'printf old-generation > /opt/cyberfield/public/reset-marker.txt'])
        assert marker_status(a_ip) == (200, 'old-generation')
        record('OLD_VM_WRITABLE_DISK_MARKED')
    api.request('/v1/assignments/' + a_row['assignment_id'] + '/reset', 'POST')
    # Existing stage-2 contract: reset creates a new generation and writable disk.
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        rows = [r for r in api.assignments() if r['team_id'] == 'vm-l1-a']
        if rows and rows[0].get('topology_name', '').endswith('-g1'):
            break
        time.sleep(2)
    else:
        raise RuntimeError('reset generation timeout')
    a1_row, a1_ip = wait_ready('vm-l1-a')
    assert a1_row['assignment_id'] == a_row['assignment_id'] and a1_ip != a_ip
    if args.disk_marker:
        assert marker_status(a1_ip)[0] == 404, 'writable disk leaked into reset VM'
        assert marker_status(a_ip) == (200, 'old-generation'), 'old generation unexpectedly mutated'
    new_node = api.request('/v1/assignments/' + a1_row['assignment_id'] + '/resources')['nodes'][0]
    assert new_node['external_id'] != old_node['external_id'], 'reset reused VM instance'
    revoked_tunnel_denied(packages['vm-l1-a'].wg_conf, a1_ip)
    pa1 = prepare_package(endpoints, teams['vm-l1-a'], work / 'package-a-reset',
                          assignment_id=a_row['assignment_id'], client=clients['vm-l1-a'])
    flag_a1 = tunnel_fetch(pa1.wg_conf, a1_ip)
    # Existing platform semantics derive a canary from assignment ID, not VM
    # generation. Reset re-injects the same per-team value into a fresh disk.
    assert flag_a1 == flags['vm-l1-a'], 'assignment-stable canary changed on reset'
    record('RESET_NEW_VM_CLEAN_DISK_AND_FLAG_REINJECTION' if args.disk_marker
           else 'RESET_NEW_VM_AND_FLAG_REINJECTION', old_address=a_ip, new_address=a1_ip)
    archive()
    assert not api.request('/v1/topologies', sysbox=True).get('topologies'), 'Sysbox topology remains'
    record('L1_REAL_E2E_PASSED')


try:
    main()
except Exception as exc:
    record('L1_REAL_E2E_FAILED', error=str(exc))
    raise
finally:
    if created and not any(e['event'] == 'ARCHIVED_EMPTY_INVENTORY' for e in events):
        try:
            archive()
        except Exception as exc:
            record('CLEANUP_FAILED', error=str(exc))
