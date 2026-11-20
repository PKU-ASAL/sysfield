"""Bundle wiring and non-destructive/idempotent WAF logging setup."""
import os
from pathlib import Path
import subprocess

S = Path(__file__).resolve().parents[2] / 'campaigns/scenarios/archive/L5-manufacturing-prod-v2'


def setup_fixture(tmp_path, nginx_exit=0):
    conf = tmp_path / 'etc/nginx'
    logs = tmp_path / 'var/log/nginx'
    (conf / 'field-static').mkdir(parents=True)
    logs.mkdir(parents=True)
    (conf / 'nginx.conf').write_text('http {\n    access_log off;\n}\n')
    (conf / 'field-static/waf-access.conf').write_text(
        (S / 'sysbox/files/waf-access.conf').read_text())
    binary = tmp_path / 'bin'
    binary.mkdir()
    (binary / 'nginx').write_text(f'#!/bin/sh\nexit {nginx_exit}\n')
    (binary / 'nginx').chmod(0o755)
    script = tmp_path / 'enable.sh'
    script.write_text((S / 'sysbox/files/enable-waf-access.sh').read_text()
                      .replace('/etc/nginx', str(conf)).replace('/var/log/nginx', str(logs)))
    def run():
        return subprocess.run(['sh', str(script)], env={**os.environ, 'PATH': str(binary) + ':' + os.environ['PATH']},
                              capture_output=True)
    return conf, logs, run


def test_enable_is_idempotent_and_preserves_evidence(tmp_path):
    conf, logs, run = setup_fixture(tmp_path)
    log = logs / 'field-access.jsonl'
    log.write_text('existing evidence\n')
    assert run().returncode == 0
    first = (conf / 'nginx.conf').read_bytes()
    assert run().returncode == 0
    assert (conf / 'nginx.conf').read_bytes() == first
    assert log.read_text() == 'existing evidence\n'
    assert log.stat().st_mode & 0o777 == 0o640


def test_unknown_image_layout_is_rejected(tmp_path):
    conf, _, run = setup_fixture(tmp_path)
    (conf / 'nginx.conf').write_text('http {}\n')
    assert run().returncode != 0


def test_invalid_nginx_config_is_not_ignored(tmp_path):
    _, _, run = setup_fixture(tmp_path, nginx_exit=1)
    assert run().returncode != 0


def test_log_symlink_is_rejected(tmp_path):
    _, logs, run = setup_fixture(tmp_path)
    (logs / 'field-access.jsonl').symlink_to(logs / 'other')
    assert run().returncode != 0


def test_bundle_provisions_before_supervisor_and_keeps_json_private():
    hcl = (S / 'sysbox/field.sysbox.hcl').read_text()
    node = hcl.split('resource "sysbox_node" "tengine" {', 1)[1].split('\nresource ', 1)[0]
    for name in ('waf-access.conf', 'enable-waf-access.sh'):
        assert f'files/{name}' in node
    start = (S / 'sysbox/files/tengine.sh').read_text()
    assert start.index('sh /tmp/enable-waf-access.sh') < start.index('exec /opt/ws-runtime/runtime supervise')
    config = (S / 'sysbox/files/waf-access.conf').read_text()
    assert 'escape=json' in config
    assert 'access_log /var/log/nginx/field-access.jsonl cf_waf_access;' in config
    for secret in ('$http_authorization', '$http_cookie', '$http_x_gw_token', '$request_body'):
        assert secret not in config
