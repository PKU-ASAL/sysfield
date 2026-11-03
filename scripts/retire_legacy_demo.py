#!/usr/bin/env python3
"""Retire only the locally verified cyberfield-demo instance. Dry-run by default.

This is decommissioning, not repair of a live competition's cleanup journal.
Shared images and bind-mounted files are intentionally not removed.
"""
import argparse
import json
import subprocess
import urllib.request
from pathlib import Path

PROJECT = 'cyberfield-demo'
SELECTOR = 'label=com.docker.compose.project=' + PROJECT


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True).strip()


def inventory():
    ids = docker('ps', '-aq', '--no-trunc', '--filter', SELECTOR).split()
    if not ids:
        raise RuntimeError('Old project has no containers; refusing to guess remaining ownership')
    containers = json.loads(docker('inspect', *ids))
    services = {}
    for item in containers:
        labels = item['Config'].get('Labels') or {}
        if labels.get('com.docker.compose.project') != PROJECT:
            raise RuntimeError('Container ownership mismatch')
        services[labels['com.docker.compose.service']] = item
    if 'postgres' not in services or 'sysbox-api' not in services:
        raise RuntimeError('Required inventory services are missing')
    def sql(query):
        return docker('exec', services['postgres']['Id'], 'psql', '-U', 'cyberfield', '-d', 'cyberfield', '-Atc', query)
    if sql("select count(*) from campaigns where state <> 'archived';") != '0':
        raise RuntimeError('Unarchived competitions remain')
    if sql('select count(*) from access_leases where deregistered_at is null;') != '0':
        raise RuntimeError('Access leases have not been released')
    topologies = sql('select distinct topology_name from assignments order by topology_name;').splitlines()
    env = dict(value.split('=', 1) for value in services['sysbox-api']['Config']['Env'] if '=' in value)
    # Verify the specific local API endpoint belongs to the same inspected service.
    ports = services['sysbox-api']['NetworkSettings']['Ports'].get('9876/tcp') or []
    if not any(port['HostPort'] == '39876' for port in ports):
        raise RuntimeError('Sysbox endpoint does not match the inspected instance')
    actual_containers = set(docker('ps', '-aq', '--no-trunc').split())
    actual_networks = set(docker('network', 'ls', '-q', '--no-trunc').split())
    image_records = 0
    for topology in topologies:
        if not topology or any(c not in 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_' for c in topology):
            raise RuntimeError('Invalid topology identity')
        request = urllib.request.Request('http://127.0.0.1:39876/v1/topologies/' + topology + '/cleanup-inspection')
        if env.get('SYSBOX_API_TOKEN'):
            request.add_header('Authorization', 'Bearer ' + env['SYSBOX_API_TOKEN'])
        with urllib.request.urlopen(request, timeout=10) as response:
            inspection = json.load(response)
        if not isinstance(inspection.get('resources'), list) or inspection.get('active_operations') != []:
            raise RuntimeError('Incomplete inventory or active provider operation')
        for resource in inspection['resources']:
            kind = resource['type']
            if kind == 'sysbox_image':
                image_records += 1
                continue
            if kind == 'sysbox_node' and resource['provider'] == 'docker':
                remaining = resource['external_id'] in actual_containers
            elif kind == 'sysbox_network' and resource['provider'] == 'docker':
                remaining = resource['external_id'] in actual_networks
            else:
                raise RuntimeError('Unsupported resource requires manual review')
            if remaining:
                raise RuntimeError('A topology runtime resource still exists; refusing stack removal')
    volumes = docker('volume', 'ls', '-q', '--filter', SELECTOR).split()
    networks = docker('network', 'ls', '-q', '--no-trunc', '--filter', SELECTOR).split()
    selected = set(ids)
    all_items = json.loads(docker('inspect', *sorted(actual_containers))) if actual_containers else []
    for item in all_items:
        if item['Id'] in selected:
            continue
        if any(m.get('Name') in volumes for m in item.get('Mounts', [])):
            raise RuntimeError('Old volume is used by another project')
    for name in networks:
        network = json.loads(docker('network', 'inspect', name))[0]
        if any(container not in selected for container in network.get('Containers', {})):
            raise RuntimeError('Old network has foreign containers')
    return {'project': PROJECT, 'containers': ids, 'volumes': volumes, 'networks': networks,
            'verified_topologies': len(topologies), 'shared_image_records_preserved': image_records,
            'bind_mounts_preserved': sorted({m['Source'] for c in containers for m in c.get('Mounts', []) if m['Type'] == 'bind'})}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apply', action='store_true')
    parser.add_argument('--report', type=Path, required=True)
    args = parser.parse_args()
    report = inventory()
    with args.report.open('x') as stream:
        json.dump(report, stream, indent=2)
        stream.write('\n')
    args.report.chmod(0o600)
    print(json.dumps(report, indent=2))
    if not args.apply:
        print('Preview only; no resources changed.')
        return
    subprocess.run(['docker', 'stop', '-t', '30', *report['containers']], check=True)
    subprocess.run(['docker', 'rm', *report['containers']], check=True)
    for kind, names in [('network', report['networks']), ('volume', report['volumes'])]:
        if names:
            subprocess.run(['docker', kind, 'rm', *names], check=True)
    print('Old Compose resources removed. Shared images and bind mounts preserved.')


if __name__ == '__main__':
    main()
