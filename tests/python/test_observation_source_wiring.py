from pathlib import Path
import yaml
ROOT=Path(__file__).resolve().parents[2]


def test_sensor_is_only_capture_writer_and_consumer_has_separate_state():
    services=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())['services']
    consumer=services['cyberfield-obs'];sensor=services['tetragon']
    assert consumer['entrypoint']==['cyberfield-obs']
    assert consumer['environment']['CYBERFIELD_OBSERVATION_SOURCE_URL']=='http://tetragon:2113'
    assert any(v.endswith(':/data/campaigns:ro') for v in consumer['volumes'])
    assert any(v.endswith(':/data/observation-consumers') for v in consumer['volumes'])
    assert not any('docker.sock' in v or '/host/proc' in v for v in consumer['volumes'])
    assert sensor['image']=='${CYBERFIELD_TETRAGON_IMAGE:-cyberfield-tetragon-source:local}'
    assert sensor['environment']['CYBERFIELD_OBS_DIR']=='/data/campaigns'
    assert any(v.endswith(':/data/campaigns') for v in sensor['volumes'])
    assert 'ports' not in sensor


def test_capture_monitor_scrapes_source_independently_of_consumer():
    config=yaml.safe_load((ROOT/'deploy/config/prometheus/prometheus.yml').read_text())
    job=next(j for j in config['scrape_configs'] if j['job_name']=='observation-capture')
    assert job['static_configs']==[{'targets':['tetragon:2113']}]


def test_sensor_requires_host_mount_identity_before_capture():
    import yaml
    from pathlib import Path
    root = Path(__file__).resolve().parents[2]
    services = yaml.safe_load((root / 'deploy/compose.yaml').read_text())['services']
    env = services['tetragon']['environment']
    assert env['CYBERFIELD_OBS_MOUNTINFO'] == '/host/proc/1/mountinfo'
    assert env['CYBERFIELD_OBS_HOST_PATH'].endswith('/campaigns')
    assert env['CYBERFIELD_OBS_VOLUME_ID'] == '${CYBERFIELD_OBS_VOLUME_ID:-}'
    source = (root / 'integrations/tetragon/source.go.in').read_text()
    assert 'Storage:storage' in source
    assert 'source.MonitorStorage(ctx)' in source
    assert 'mux.HandleFunc("/health",source.Health)' in source


def test_compressed_readers_have_only_read_only_representation_mounts():
    services = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']
    for name in ('cyberfield-gateway', 'cyberfield-obs', 'cyberfield-process-exporter'):
        service = services[name]
        assert service['environment']['CYBERFIELD_OBS_COMPRESSED_ROOT'] == '${CYBERFIELD_OBS_COMPRESSED_ROOT:-}'
        assert any(v.endswith('/observation-consumers/archive:/data/archive:ro') for v in service['volumes'])
    assert 'CYBERFIELD_OBS_COMPRESSED_ROOT' not in services['tetragon']['environment']
