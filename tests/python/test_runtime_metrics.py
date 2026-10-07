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
    unavailable = alerts['CyberFieldRuntimeDiagnosticsUnavailable']
    assert 'up{job="runtime-operations"} == 0' in unavailable['expr']
    assert 'absent(up{job="runtime-operations"})' in unavailable['expr']
    assert unavailable['for'] == '2m'
    assert 'status=~"blocked|failed|apply_failed"' in alerts['CyberFieldRuntimeOperationBlocked']['expr']
    assert 'cyberfield_runtime_oldest_age_seconds' in alerts['CyberFieldRuntimeOperationStalled']['expr']
    for alert in alerts.values():
        assert alert['labels']['severity'] == 'warning'
        assert 'runbook_url' in alert['annotations']
        assert 'assignment_id' not in alert['expr']
        assert 'team_id' not in alert['expr']
