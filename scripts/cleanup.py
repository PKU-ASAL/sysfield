#!/usr/bin/env python3
"""Release an instance's campaigns through its authenticated lifecycle API.

Keep scores, identities, metadata and backups. Never infer resource ownership
from a Docker/Sysbox name, stop the reconciler or bypass cleanup completion.
"""
from __future__ import annotations
import argparse
import os
from pathlib import Path
import re
import time
import lib
from instance import ROOT, resolve_instance
from compose import run

CAMPAIGN_ID = re.compile(r'[a-z0-9][a-z0-9-]{0,62}\Z')


def inventory(api_url, request):
    payload = request(f'{api_url}/v1/campaigns', authenticated=True)
    rows = payload.get('campaigns') if isinstance(payload, dict) else None
    if not isinstance(rows, list) or any(not isinstance(r, dict) or not CAMPAIGN_ID.fullmatch(str(r.get('id', ''))) for r in rows):
        raise ValueError('invalid campaign inventory; no cleanup fallback is permitted')
    if len({r['id'] for r in rows}) != len(rows):
        raise ValueError('duplicate campaign inventory')
    return {r['id']: r for r in rows}


def archive_and_wait(api_url: str, campaign_ids=None, *, request=None, timeout=900):
    request = request or lib.http_json
    api_url = api_url.rstrip('/')
    rows = inventory(api_url, request)
    ids = list(rows) if campaign_ids is None else list(campaign_ids)
    if any(cid not in rows for cid in ids):
        raise ValueError('campaign is absent from the selected instance; refusing cleanup')
    for cid in ids:
        if rows[cid].get('state') != 'archived':
            request(f'{api_url}/v1/campaigns/{cid}/archive', method='POST', authenticated=True)
    pending = set(ids)
    deadline = time.monotonic() + timeout
    while pending:
        current = inventory(api_url, request)
        pending = {cid for cid in pending if current.get(cid, {}).get('cleanup_state') != 'complete'}
        if not pending:
            break
        if time.monotonic() >= deadline:
            raise TimeoutError('cleanup remains pending: ' + ', '.join(sorted(pending)))
        time.sleep(min(1, max(0, deadline - time.monotonic())))
    return ids


def verify_instance(api_url: str, project: str, *, runtime_id: str, request=None) -> None:
    request = request or lib.http_json
    identity = request(api_url.rstrip('/') + '/v1/platform/instance', authenticated=True)
    if not isinstance(identity, dict) or identity.get('instance_id') != project or identity.get('runtime_id') != runtime_id:
        raise ValueError('instance identity mismatch; no campaign will be changed')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project')
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--api-url', help='authenticated public/web origin of the selected instance')
    parser.add_argument('--timeout', type=int, default=900)
    args = parser.parse_args()
    if args.timeout <= 0:
        parser.error('timeout must be positive')
    try:
        ctx = resolve_instance(project=args.project, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
        api_url = args.api_url or ctx.settings.get('WEB_URL') or ctx.settings.get('CYBERFIELD_AUTH_ORIGIN') or ctx.settings.get('CYBERFIELD_PUBLIC_URL') or f"http://127.0.0.1:{ctx.settings.get('CYBERFIELD_WEB_PORT') or '39888'}"
        containers = run(ctx, 'ps', '-q', 'cyberfieldd', capture_output=True).stdout.split()
        if len(containers) != 1 or not re.fullmatch(r'[0-9a-f]{64}', containers[0]):
            raise ValueError('selected instance must have exactly one running control-plane container')
        verify_instance(api_url, ctx.project, runtime_id=containers[0][:12])
        ids = archive_and_wait(api_url, timeout=args.timeout)
        print(f'Released {len(ids)} campaign(s) in {ctx.project}; scores, records, identities and backups retained.')
    except (ValueError, OSError, RuntimeError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
