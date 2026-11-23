import importlib.util
import json
from pathlib import Path
from unittest.mock import patch

import pytest

path = Path(__file__).resolve().parents[2] / 'deploy/test/worker-vm/prepare-network.py'
spec = importlib.util.spec_from_file_location('worker_network_prepare', path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def simulate(links=None, addresses=None, routes=None):
    calls = []
    replies = iter([links or [], addresses or [], routes or []])

    def run(ip, *args):
        calls.append(args)
        class Result:
            stdout = json.dumps(next(replies)) if args[0] == '-j' else ''
        return Result()
    return calls, run


@pytest.mark.parametrize('inventory', [
    {'links': [{'ifname': module.BRIDGE}]},
    {'addresses': [{'addr_info': [{'local': '10.203.254.8', 'prefixlen': 28}]}]},
    {'routes': [{'dst': '10.203.0.0/16'}]},
])
def test_conflict_prevents_all_mutations(inventory):
    calls, run = simulate(**inventory)
    with patch.object(module.os, 'geteuid', return_value=0), patch.object(module.shutil, 'which', return_value='/usr/sbin/ip'), patch.object(module, 'run', run):
        with pytest.raises(RuntimeError):
            module.prepare()
    assert all(args[0] == '-j' for args in calls)


def test_only_test_bridge_and_taps_are_configured():
    calls, run = simulate(routes=[{'dst': 'default'}])
    with patch.object(module.os, 'geteuid', return_value=0), patch.object(module.shutil, 'which', return_value='/usr/sbin/ip'), patch.object(module, 'run', run):
        module.prepare()
    writes = [args for args in calls if args[0] != '-j']
    assert len([args for args in writes if args[:2] == ('tuntap', 'add')]) == len(module.TAPS) == 3
    assert all(any(name in args for name in (module.BRIDGE, *module.TAPS)) for args in writes)
    assert not any('delete' in args or 'del' in args or args[0] == 'route' for args in writes)
