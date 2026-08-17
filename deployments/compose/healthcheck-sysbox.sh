#!/bin/sh
set -eu

url=${CYBERFIELD_SYSBOX_URL:-}
token=${CYBERFIELD_SYSBOX_TOKEN:-}
agent=${CYBERFIELD_SYSBOX_AGENT_ID:-}
[ -n "$url" ] || { printf 'sysbox health: URL is required\n' >&2; exit 1; }
[ -n "$token" ] || { printf 'sysbox health: token is required\n' >&2; exit 1; }
[ -n "$agent" ] || { printf 'sysbox health: agent ID is required\n' >&2; exit 1; }

export CYBERFIELD_HEALTH_SYSBOX_URL=$url
export CYBERFIELD_HEALTH_SYSBOX_TOKEN=$token
export CYBERFIELD_HEALTH_SYSBOX_AGENT=$agent
python3 - <<'PY'
import json
import os
import sys
import urllib.error
import urllib.request

base = os.environ['CYBERFIELD_HEALTH_SYSBOX_URL']
token = os.environ['CYBERFIELD_HEALTH_SYSBOX_TOKEN']
agent = os.environ['CYBERFIELD_HEALTH_SYSBOX_AGENT']

def get(path, component):
    request = urllib.request.Request(
        base.rstrip('/') + path,
        headers={'Authorization': 'Bearer ' + token},
    )
    try:
        with urllib.request.urlopen(request, timeout=2) as response:
            return json.load(response)
    except (OSError, urllib.error.URLError, json.JSONDecodeError) as error:
        raise SystemExit(component + ' is unavailable: ' + str(error)) from None

health = get('/v1/health', 'sysbox API')
if health.get('status') not in ('ok', 'healthy'):
    raise SystemExit('sysbox API health is not ready')
agent_state = get('/v1/agents/' + agent, 'sysbox agent')
if agent_state.get('status') != 'online':
    raise SystemExit('sysbox agent is not online')
inventory = get('/v1/agents/' + agent + '/inventory', 'sysbox agent inventory')
if inventory.get('status') != 'fresh' or inventory.get('stale') is True:
    raise SystemExit('sysbox agent inventory is stale')
PY
