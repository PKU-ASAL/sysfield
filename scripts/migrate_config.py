"""Convert legacy deployment settings offline; never moves data or contacts Docker."""
from __future__ import annotations
import argparse
import os
from pathlib import Path
import re
import shlex

VOLUMES = {
    'SYSFIELD_POSTGRES_VOLUME': 'cyberfield-pg',
    'SYSFIELD_SERVICE_TOKENS_VOLUME': 'cyberfield-service-tokens',
    'SYSFIELD_OBSERVATION_IDENTITY_VOLUME': 'cyberfield-observation-identity',
    'SYSFIELD_PROCESS_STATE_VOLUME': 'cyberfield-process-state',
}

def convert(source: Path, destination: Path) -> None:
    if source.resolve() == destination.resolve():
        raise ValueError('source and destination must differ')
    lines, names, values = [], set(), {}
    for number, line in enumerate(source.read_text().splitlines(), 1):
        match = re.match(r'^(\s*(?:export\s+)?)([A-Za-z_][A-Za-z0-9_]*)(\s*=.*)$', line)
        if not match:
            lines.append(line)
            continue
        prefix, old, rest = match.groups()
        new = 'SYSFIELD_' + old[len('CYBERFIELD_'):] if old.startswith('CYBERFIELD_') else old
        if old == 'CYBERFIELD_GATEWAY_CYBERFIELD_URL':
            new = 'SYSFIELD_GATEWAY_SYSFIELD_URL'
        if re.search(r'\$(?:\{)?CYBERFIELD_', rest):
            raise ValueError(f'legacy variable interpolation in {new} on line {number}: resolve it explicitly before conversion')
        if new in names:
            raise ValueError(f'duplicate or mixed setting {new} at line {number}')
        names.add(new)
        raw = rest.split('=', 1)[1].strip()
        if new in ('PROJECT', 'COMPOSE_PROJECT_NAME', 'SYSFIELD_COMPOSE_PROJECT', 'SYSFIELD_DATA_DIR'):
            try:
                parts = shlex.split(raw, comments=True)
            except ValueError:
                raise ValueError(f'invalid literal selector {new}') from None
            if len(parts) != 1 or '$' in parts[0]:
                raise ValueError(f'explicit literal selector {new} is required')
            values[new] = parts[0]
        lines.append(prefix + new + rest)
    projects = [values[name] for name in ('PROJECT', 'COMPOSE_PROJECT_NAME', 'SYSFIELD_COMPOSE_PROJECT') if values.get(name)]
    if len(set(projects)) > 1:
        raise ValueError('project selectors conflict; verify the actual legacy instance identity')
    project = projects[0] if projects else 'cyberfield'
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', project):
        raise ValueError('explicit literal legacy project identity is required')
    data = values.get('SYSFIELD_DATA_DIR', '')
    if not data or not Path(data).is_absolute():
        raise ValueError('source must declare the actual absolute legacy data root')
    additions = {'COMPOSE_PROJECT_NAME': project, 'SYSFIELD_POSTGRES_USER': 'cyberfield',
                 'SYSFIELD_POSTGRES_DB': 'cyberfield', 'SYSFIELD_POSTGRES_PASSWORD': 'cyberfield'}
    additions.update({key: project+'_'+volume for key, volume in VOLUMES.items()})
    lines += ['', '# Preserve legacy state identities. Verify against actual mounts before deployment.']
    for key, value in additions.items():
        if key not in names: lines.append(key+'='+value)
    # New sensor accepts the old verified volume marker; archive bytes stay intact.
    lines.append('# Rebuild application and Tetragon images; old images do not understand SYSFIELD_* settings.')
    fd = os.open(destination, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as stream:
        stream.write('\n'.join(lines)+'\n')
    print('Converted private configuration; verify image versions and physical volume identities before use.')

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    try: convert(args.source, args.output)
    except (OSError, ValueError) as exc: parser.exit(1, str(exc)+'\n')

if __name__ == '__main__': main()
