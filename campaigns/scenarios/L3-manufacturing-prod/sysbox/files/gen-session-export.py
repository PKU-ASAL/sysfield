#!/usr/bin/env python3
"""Legacy OA export: DES-CBC, first 8 bytes of the textual key, zero IV, PKCS#7, base64."""
import os, subprocess
from pathlib import Path

def generate(token, key, destination):
    if len(token) != 64 or any(c not in '0123456789abcdef' for c in token):
        raise ValueError('invalid session token')
    if len(key.encode()) < 8: raise ValueError('DES key needs at least 8 bytes')
    plain = f"-- OA maintenance export 2026-09-30\nINSERT INTO sessions (token, username, created) VALUES ('{token}', 'ops_liu', '2026-09-30 03:00:00');\n"
    result = subprocess.run(['openssl','enc','-des-cbc','-provider','default','-provider','legacy',
        '-K',key.encode()[:8].hex(),'-iv','0000000000000000','-nosalt','-a'],
        input=plain.encode(),capture_output=True,check=True)
    path=Path(destination); path.parent.mkdir(parents=True,exist_ok=True)
    path.write_bytes(result.stdout); path.chmod(0o644)
if __name__ == '__main__':
    generate(os.environ['SESSION_TOKEN'],os.environ['DES_KEY'],
        '/srv/exchange/oa_maintenance/session_export_0930.sql')
