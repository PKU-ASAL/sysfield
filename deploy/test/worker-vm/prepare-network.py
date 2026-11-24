#!/usr/bin/env python3
"""Prepare a dedicated management bridge and two TAPs. Run by the operator.

No physical interfaces, firewall, NAT, default route or existing links are changed.
Existing names always cause rejection; partial failures retain resources for review.
"""
import ipaddress
import json
import os
import shutil
import subprocess
import sys

NETWORK = ipaddress.ip_network('10.203.254.0/28')
BRIDGE = 'sfw-br01'
TAPS = ('sfw-tap01', 'sfw-tap02', 'sfw-tap03')
OWNER_UID = 1000
ALIAS = 'sysfield-worker-e2e:management-20261116'


def run(ip, *args):
    return subprocess.run([ip, *args], check=True, capture_output=True, text=True)


def prepare():
    if os.geteuid() != 0:
        raise RuntimeError('Run this reviewed script using sudo.')
    ip = shutil.which('ip', path='/usr/sbin:/usr/bin:/sbin:/bin')
    if not ip:
        raise RuntimeError('iproute2 is required')
    links = json.loads(run(ip, '-j', 'link', 'show').stdout)
    names = {link['ifname'] for link in links}
    if names.intersection((BRIDGE, *TAPS)):
        raise RuntimeError('Test interface already exists; refusing to adopt or delete it')
    addresses = json.loads(run(ip, '-j', '-4', 'address', 'show').stdout)
    for link in addresses:
        for address in link.get('addr_info', []):
            existing = ipaddress.ip_network(
                f"{address['local']}/{address['prefixlen']}", strict=False)
            if NETWORK.overlaps(existing):
                raise RuntimeError('Test subnet overlaps an existing address')
    routes = json.loads(run(ip, '-j', '-4', 'route', 'show', 'table', 'all').stdout)
    for route in routes:
        destination = route.get('dst', 'default')
        if destination != 'default' and NETWORK.overlaps(
                ipaddress.ip_network(destination, strict=False)):
            raise RuntimeError('Test subnet overlaps an existing route')
    run(ip, 'link', 'add', 'name', BRIDGE, 'type', 'bridge')
    run(ip, 'link', 'set', 'dev', BRIDGE, 'alias', ALIAS)
    run(ip, 'address', 'add', '10.203.254.1/28', 'dev', BRIDGE)
    for tap in TAPS:
        run(ip, 'tuntap', 'add', 'dev', tap, 'mode', 'tap', 'user', str(OWNER_UID))
        run(ip, 'link', 'set', 'dev', tap, 'alias', ALIAS)
        run(ip, 'link', 'set', 'dev', tap, 'master', BRIDGE)
        run(ip, 'link', 'set', 'dev', tap, 'up')
    run(ip, 'link', 'set', 'dev', BRIDGE, 'up')
    print(json.dumps({'bridge': BRIDGE, 'taps': TAPS, 'owner_uid': OWNER_UID,
                      'host_address': '10.203.254.1/28',
                      'guest_addresses': ['10.203.254.2', '10.203.254.3', '10.203.254.4'],
                      'firewall_isolation_verified': False}))


if __name__ == '__main__':
    try:
        prepare()
    except (RuntimeError, ValueError, subprocess.SubprocessError) as exc:
        print(f'Network preparation stopped: {exc}', file=sys.stderr)
        print('Do not delete or adopt existing interfaces automatically. '
              'Inspect partial resources before retrying.', file=sys.stderr)
        sys.exit(1)
