"""Regression coverage for the manufacturing SafeLine event chain and gate boundary."""
import os
from pathlib import Path
import subprocess

S = Path(__file__).resolve().parents[2] / 'campaigns/scenarios/archive/L5-manufacturing-prod-v2'


def test_detector_uses_luigi_not_unsupported_legacy_acl_reporting():
    script = (S / 'sysbox/files/sl-detect.sh').read_text()
    assert 'mgt_server_addr: ""' in script
    assert '/api/ACLRuleExecutionLogAPI' in script
    assert 'web_log: http://safeline-luigi/api/log/envelop' in script


def test_seed_has_bounded_wait_atomic_insert_and_conflict_guard():
    s = (S / 'sysbox/files/seed-waf-site.sh').read_text()
    assert 'ON_ERROR_STOP=1' in s and 'BEGIN;' in s and 'COMMIT;' in s
    assert 'mgt_website' in s and 'INSERT INTO sites' in s
    assert 'ON CONFLICT' in s and 'ROLLBACK' in s
    assert 'seq 1 90' in s
    assert 'UPDATE mgt_website' not in s


def test_native_postgres_bootstrap_is_not_assumed_to_run():
    hcl = (S / 'sysbox/field.sysbox.hcl').read_text()
    node = hcl.split('resource "sysbox_node" "sl-pg" {', 1)[1].split('\nresource ', 1)[0]
    for f in ('seed-waf-site.sh', 'check-waf-events.sh', 'seed-waf-probe.sh', 'round-materials.sh'):
        assert 'files/' + f in node
    assert 'sh /tmp/seed-waf-probe.sh' in node
    assert 'nohup sh /tmp/seed-waf-site.sh' in node
    assert '/tmp/waf-site-seed.log' in node
    assert 'ROUND_SEED = "${var.dmz-flag}"' in node
    env = node.split('  env = {', 1)[1].split('\n  }', 1)[0]
    assert 'ROUND_SEED' not in env and 'GW_TOKEN' not in env
    assert 'check "waf_attack_event"' in hcl
    assert 'argv = ["/bin/bash", "/tmp/check-waf-events.sh"]' in hcl


def static_fixture(tmp_path, nginx_exit=0):
    conf = tmp_path / 'nginx'
    (conf / 'conf.d').mkdir(parents=True)
    (conf / 'nginx.conf').write_text('http {\n include /etc/nginx/conf.d/*.conf;\n}\n'.replace('/etc/nginx', str(conf)))
    (conf / 'conf.d/field-portal.conf').write_text('server { listen 80; }\n')
    binary = tmp_path / 'bin'; binary.mkdir()
    (binary / 'nginx').write_text(f'#!/bin/sh\nexit {nginx_exit}\n'); (binary / 'nginx').chmod(0o755)
    script = tmp_path / 'enable.sh'
    script.write_text((S / 'sysbox/files/enable-waf-static-site.sh').read_text().replace('/etc/nginx', str(conf)))
    def run():
        return subprocess.run(['sh',str(script)],capture_output=True,
                              env={**os.environ, 'PATH':str(binary)+':'+os.environ['PATH']})
    return conf,run


def test_tcd_generated_sites_cannot_bypass_gateway(tmp_path):
    conf,run=static_fixture(tmp_path)
    assert run().returncode==0
    first=(conf/'nginx.conf').read_bytes()
    assert run().returncode==0 and first==(conf/'nginx.conf').read_bytes()
    text=first.decode()
    assert '/conf.d/*.conf;' not in text
    assert '/conf.d/field-portal.conf;' in text
    assert '/conf.d/ws-extra-*.conf;' in text
    assert '/conf.d/_safeline_variables_hash_*.conf;' in text
    assert '_safeline_sites.conf' not in text
    # TCD may regenerate its files later; they must remain unreachable from nginx.conf.
    (conf/'conf.d/_safeline_sites.conf').write_text('include /etc/nginx/sites-enabled/IF_*;\n')
    assert run().returncode==0 and first==(conf/'nginx.conf').read_bytes()


def test_static_unknown_layout_fails(tmp_path):
    conf,run=static_fixture(tmp_path)
    (conf/'nginx.conf').write_text('http {}\n')
    assert run().returncode!=0


def test_static_nginx_failure_is_fatal(tmp_path):
    _,run=static_fixture(tmp_path,1)
    assert run().returncode!=0


def test_log_check_requires_fresh_basic_detail_and_no_gate_shortcut():
    s=(S/'sysbox/files/check-waf-events.sh').read_text()
    assert '/proc/sys/kernel/random/uuid' in s
    assert 'JOIN mgt_detect_log_detail' in s and 'event_id' in s
    assert "b.rule_id = 'm_sqli'" in s
    assert 'manufacturing-seed.internal' in s
    assert 'X-GW-Token' in s
    assert 'expected SQLi 403' in s
    assert 'default_transaction_read_only=on' in s
    assert 'DELETE FROM' not in s


def test_static_site_guard_is_wired_before_start():
    hcl=(S/'sysbox/field.sysbox.hcl').read_text()
    node=hcl.split('resource "sysbox_node" "tengine" {',1)[1].split('\nresource ',1)[0]
    assert 'files/enable-waf-static-site.sh' in node
    s=(S/'sysbox/files/tengine.sh').read_text()
    assert s.index('sh /tmp/enable-waf-static-site.sh') < s.index('exec /opt/ws-runtime/runtime supervise')


def test_policy_publication_waits_for_seed_and_is_a_required_auxiliary():
    hcl=(S/'sysbox/field.sysbox.hcl').read_text()
    node=hcl.split('resource "sysbox_node" "sl-mgt" {',1)[1].split('\nresource ',1)[0]
    assert 'SERVICE_AUX2 = "/bin/sh /tmp/publish-waf-site.sh"' in node
    assert 'files/publish-waf-site.sh' in node
    s=(S/'sysbox/files/publish-waf-site.sh').read_text()
    assert 'timeout 300' in s and 'seq 1 8' in s
    assert s.index('gen-tengine-website') < s.index('semantics default m_sqli')
    assert 'manufacturing-seed.internal' in s
    assert 'while :; do sleep 3600; done' in s
    assert '[ ! -f "$ready" ] || exit 0' in s


def test_policy_publication_retries_then_preserves_operator_mode(tmp_path):
    mgt=tmp_path/'mgt'; calls=tmp_path/'calls'; count=tmp_path/'count'
    mgt.write_text(f'''#!/bin/sh
echo "$*" >> '{calls}'
if [ "$1" = gen-tengine-website ]; then
 if [ ! -f '{count}' ]; then touch '{count}'; exit 0; fi
 echo 'restore website (id: 2, domain: [manufacturing-seed.internal], port: [80]) success'
fi
''');mgt.chmod(0o755)
    script=tmp_path/'publish.sh'
    script.write_text((S/'sysbox/files/publish-waf-site.sh').read_text()
                      .replace('/app/data',str(tmp_path/'data'))
                      .replace('/app/mgt',str(mgt))
                      .replace('/tmp/waf-site-publish.log',str(tmp_path/'publish.log'))
                      .replace('sleep 2','sleep 0'))
    a=subprocess.run(['sh',str(script),'--publish'],capture_output=True)
    assert a.returncode==0,a.stderr
    assert calls.read_text().splitlines()==['gen-tengine-website','gen-tengine-website','semantics default m_sqli']
    assert subprocess.run(['sh',str(script),'--publish']).returncode==0
    assert len(calls.read_text().splitlines())==3


def test_failed_policy_publish_does_not_mark_ready(tmp_path):
    mgt=tmp_path/'mgt'
    mgt.write_text('''#!/bin/sh
if [ "$1" = gen-tengine-website ]; then
 echo 'restore website (id: 2, domain: [manufacturing-seed.internal], port: [80]) success'
 exit 0
fi
exit 7
''');mgt.chmod(0o755)
    script=tmp_path/'publish.sh'
    script.write_text((S/'sysbox/files/publish-waf-site.sh').read_text()
                      .replace('/app/data',str(tmp_path/'data'))
                      .replace('/app/mgt',str(mgt))
                      .replace('/tmp/waf-site-publish.log',str(tmp_path/'publish.log')))
    assert subprocess.run(['sh',str(script),'--publish']).returncode!=0
    assert not (tmp_path/'data/sysfield-waf-site2.ready').exists()
