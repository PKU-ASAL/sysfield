"""The runtime scrape must distinguish a failed exporter from an empty journal."""
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]


def test_runtime_scrape_is_independent_and_bounded():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/prometheus.yml').read_text())
    job = next(job for job in config['scrape_configs'] if job['job_name'] == 'runtime-operations')
    assert job['metrics_path'] == '/runtime-metrics'
    assert job['scrape_timeout'] == '6s'
    assert job['static_configs'] == [{'targets': ['resource-exporter:39892']}]
    assert '/etc/prometheus/runtime-alerts.yml' in config['rule_files']


def test_runtime_alerts_keep_unavailable_separate_from_backlog():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/runtime-alerts.yml').read_text())
    alerts = {rule['alert']: rule for group in config['groups'] for rule in group['rules']}
    unavailable = alerts['sysfieldRuntimeDiagnosticsUnavailable']
    assert 'up{job="runtime-operations"} == 0' in unavailable['expr']
    assert 'absent(up{job="runtime-operations"})' in unavailable['expr']
    assert unavailable['for'] == '2m'
    assert 'status=~"blocked|failed|apply_failed"' in alerts['sysfieldRuntimeOperationBlocked']['expr']
    assert 'sysfield_runtime_oldest_age_seconds' in alerts['sysfieldRuntimeOperationStalled']['expr']
    for alert in alerts.values():
        assert alert['labels']['severity'] == 'warning'
        assert 'runbook_url' in alert['annotations']
        assert 'assignment_id' not in alert['expr']
        assert 'team_id' not in alert['expr']


def test_sensor_scrape_keeps_only_bounded_loss_counters():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/prometheus.yml').read_text())
    jobs = {job['job_name']: job for job in config['scrape_configs']}
    assert 'tetragon' in jobs
    job = jobs['tetragon']
    assert job['static_configs'] == [{'targets': ['tetragon:2112']}]
    assert job['scrape_timeout'] == '5s'
    assert job['metric_relabel_configs'] == [{
        'source_labels': ['__name__'], 'action': 'keep',
        'regex': 'tetragon_(notify_overflowed_events_total|ringbuf_perf_event_lost_total|ringbuf_queue_lost_total)',
    }]


def test_sensor_loss_alerts_use_new_counter_increases_not_lifetime_totals():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/runtime-alerts.yml').read_text())
    sensor = next(group for group in config['groups'] if group['name'] == 'sysfield-sensor')
    expected = {'tetragon_notify_overflowed_events_total', 'tetragon_ringbuf_perf_event_lost_total',
                'tetragon_ringbuf_queue_lost_total'}
    assert len(sensor['rules']) == 3
    for rule in sensor['rules']:
        assert rule['expr'].startswith('increase(') and rule['expr'].endswith('[5m]) > 0')
        assert rule.get('for', '0m') == '0m'
        assert 'absent(' not in rule['expr'] and 'up{' not in rule['expr']
        assert any(metric in rule['expr'] for metric in expected)


def _jobs():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/prometheus.yml').read_text())
    return {job['job_name']: job for job in config['scrape_configs']}


def test_blackbox_probes_from_the_workers_own_blackbox_when_the_collector_names_one_else_from_the_control_plane():
    rules = _jobs()['blackbox']['relabel_configs']
    default = next(i for i, r in enumerate(rules) if r.get('target_label') == '__address__' and r.get('replacement') == 'host.docker.internal:9115')
    per_worker = next(i for i, r in enumerate(rules) if r.get('source_labels') == ['__meta_sysfield_probe_host'])
    assert per_worker > default, 'the worker rule must come after the default or it would be overwritten'
    rule = rules[per_worker]
    assert rule['target_label'] == '__address__' and rule['regex'] == '(.+)' and rule['replacement'] == '$1'
    assert rule['regex'] != '.*', 'an empty label must keep the default, not blank the address'
    # The probed address must be fixed from the SD address before the scrape address is rewritten.
    param = next(i for i, r in enumerate(rules) if r.get('target_label') == '__param_target')
    assert param < default


def test_the_collectors_own_metrics_are_scraped_so_missing_data_can_be_told_from_nothing_to_probe():
    job = _jobs()['sla-collector']
    assert job['static_configs'] == [{'targets': ['sla-collector:39890']}]


def test_sla_alerts_tell_an_unreachable_probe_host_from_a_service_that_is_down():
    config = yaml.safe_load((ROOT / 'deploy/config/prometheus/runtime-alerts.yml').read_text())
    group = next(g for g in config['groups'] if g['name'] == 'sysfield-sla')
    alerts = {r['alert']: r for r in group['rules']}
    host = alerts['sysfieldSLAProbeHostUnreachable']
    assert 'up{job="blackbox"' in host['expr'] and 'by (worker)' in host['expr'] and '== 0' in host['expr']
    assert 'probe_success' not in host['expr'], 'a down service is probe_success=0, a down probe host is up=0: different alerts'
    assert alerts['sysfieldSLAWorkerUnprobed']['expr'] == 'sla_collector_worker_unprobed == 1'
    assert alerts['sysfieldSLAWorkerUnreadable']['expr'] == 'sla_collector_worker_error == 1'
    for alert in alerts.values():
        assert alert['labels']['severity'] == 'warning' and 'runbook_url' in alert['annotations'] and alert.get('for')
