"""Bundle-only logging changes preserve command semantics and bypass routing."""
from pathlib import Path
import os, subprocess

S=Path(__file__).resolve().parents[2]/'campaigns/scenarios/archive/L5-port-customs-v2'

def test_detached_services_persist_logs():
    h=(S/'sysbox/field.sysbox.hcl').read_text()
    for node in ['wiki','mail','settlement','opsdesk','portal','ovpn-gw']:
        b=h.split(f'resource "sysbox_node" "{node}" {{',1)[1].split('\nresource ',1)[0]
        assert 'source      = "files/run-with-log.sh"' in b
        assert '"/bin/sh", "/tmp/run-with-log.sh"' in b
    assert '"/usr/sbin/sshd", "-D", "-e"' in h

def test_wrapper_append_exit_and_arguments(tmp_path):
    logdir=tmp_path/'log';p=tmp_path/'wrapper.sh'
    p.write_text((S/'sysbox/files/run-with-log.sh').read_text().replace('/var/log/sysfield',str(logdir)))
    args=['sh',str(p),'sh','-c','printf "%s\\n" "$1"; echo stderr >&2; exit 7','sh','space ; not a command']
    for _ in range(2): assert subprocess.run(args).returncode==7
    text=(logdir/'service.log').read_text()
    assert text.count('space ; not a command')==2 and text.count('stderr')==2
    assert (logdir/'service.log').stat().st_mode&0o777==0o600

def test_wrapper_refuses_symlink(tmp_path):
    d=tmp_path/'log';d.mkdir();target=tmp_path/'private';target.write_text('unchanged')
    (d/'service.log').symlink_to(target)
    p=tmp_path/'wrapper.sh';p.write_text((S/'sysbox/files/run-with-log.sh').read_text().replace('/var/log/sysfield',str(d)))
    assert subprocess.run(['sh',str(p),'echo','bad']).returncode!=0
    assert target.read_text()=='unchanged'

def test_stream_is_logged_but_stays_l4():
    s=(S/'sysbox/files/tengine.sh').read_text()
    block=s.split('cat > /etc/nginx/stream-conf.d/l5-v2-stream.conf',1)[1].split('STREAMCONF\n',2)[1]
    assert 'listen 8080;' in block and 'proxy_pass ${PORTAL_IP}:80;' in block
    assert 'access_log /var/log/nginx/field-stream.jsonl l5_stream;' in block
    assert 't1k_' not in block
    assert "<<'STREAMLOG'" in s and 'escape=json' in s

def test_version_bumped_without_image_changes():
    assert 'version: 1.0.3' in (S/'metadata.yaml').read_text()
