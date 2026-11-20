import json, os
from pathlib import Path
from importlib.resources import files
node = os.environ['NODE_NAME']
if node not in ('honeypot-dev', 'honeypot-core'):
    raise SystemExit('invalid honeypot identity')
c = json.loads(files('opencanary').joinpath('data/settings.json').read_text())
for k in c:
    if k.endswith('.enabled'):
        c[k] = False
c.update({'device.node_id': node, 'http.enabled': True, 'http.port': 8080,
          'httpproxy.port': 8088, 'http.skin': 'nasLogin', 'http.banner': 'nginx',
          'http.log_unimplemented_method_requests': True,
          'http.log_redirect_request': True, 'ip.ignorelist': ['127.0.0.1']})
c['logger'] = {'class': 'PyLogger', 'kwargs': {
    'formatters': {'plain': {'format': '%(message)s'}},
    'handlers': {'file': {'class': 'logging.handlers.RotatingFileHandler',
                        'filename': '/var/lib/honeypot/hits.jsonl',
                        'maxBytes': 10485760, 'backupCount': 3, 'formatter': 'plain'}}}}
Path('/etc/opencanaryd/opencanary.conf').write_text(json.dumps(c, indent=2))
