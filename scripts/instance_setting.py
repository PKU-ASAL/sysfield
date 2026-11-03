"""Read a validated, non-secret instance setting for Make without sourcing dotenv."""
import argparse
import os
from pathlib import Path
from instance import resolve_instance

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--env-file', type=Path, required=True)
parser.add_argument('field', choices=['project', 'profiles', 'web_url', 'backup_root'])
args = parser.parse_args()
try:
    ctx = resolve_instance(project=None, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
    values = {
        'project': ctx.project,
        'profiles': ' '.join(ctx.profiles),
        'web_url': ctx.settings.get('WEB_URL') or ctx.settings.get('CYBERFIELD_PUBLIC_URL') or f"http://127.0.0.1:{ctx.settings.get('CYBERFIELD_WEB_PORT') or '39888'}",
        'backup_root': str(ctx.backup_root),
    }
    print(values[args.field])
except (OSError, ValueError) as error:
    parser.exit(1, str(error) + '\n')
