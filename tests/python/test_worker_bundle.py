"""The worker bundle: what a worker host needs from this repository, and no more."""
import importlib.util
import io
import json
import subprocess
import sys
import tarfile
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('worker_bundle', ROOT / 'scripts/worker_bundle.py')
worker_bundle = importlib.util.module_from_spec(spec)
spec.loader.exec_module(worker_bundle)


def names() -> list[str]:
    with tarfile.open(fileobj=io.BytesIO(worker_bundle.build()), mode='r:gz') as archive:
        return archive.getnames()


def test_bundle_holds_the_setup_tool_the_worker_stack_and_its_configuration():
    found = names()
    for required in ('sysfield', 'scripts/sysfield.py', 'scripts/sysbox_setup.py', 'scripts/compose.py',
                     'scripts/instance.py', 'deploy/worker/compose.yaml', 'deploy/config/sysbox/host.yaml',
                     'deploy/config/sysbox/agent.yaml', 'deploy/config/tetragon/tracingpolicy.yaml'):
        assert required in found, required


def test_bundle_leaves_out_everything_a_worker_must_not_or_need_not_have():
    for name in names():
        assert not name.startswith(('services/', 'apps/', 'campaigns/', 'tests/', 'docs/', '.git')), name
        assert name != 'deploy/compose.yaml' and '.env' not in Path(name).name and '__pycache__' not in name


def test_bundle_is_reproducible():
    assert worker_bundle.build() == worker_bundle.build()


def test_worker_tools_run_from_an_extracted_bundle(tmp_path):
    with tarfile.open(fileobj=io.BytesIO(worker_bundle.build()), mode='r:gz') as archive:
        archive.extractall(tmp_path, filter='data')
    assert (tmp_path / 'sysfield').stat().st_mode & 0o111
    result = subprocess.run([sys.executable, str(tmp_path / 'scripts/sysfield.py'), 'sysbox', 'prepare', '--help'],
                            capture_output=True, text=True, cwd=tmp_path)
    assert result.returncode == 0 and '--env-file' in result.stdout
    # A worker prepares a complete Sysbox of its own from the bundled configuration.
    result = subprocess.run([sys.executable, '-c', 'import sysbox_setup, compose; '
                             'print(sorted(sysbox_setup.configurations({"host_backend": "x"}, "w")))'],
                            capture_output=True, text=True, cwd=tmp_path / 'scripts')
    assert result.returncode == 0, result.stderr
    assert "['api/sysbox.yaml', 'host/sysbox.yaml', 'worker/agent.yaml']" in result.stdout


GOOD = dict(control_url='http://10.0.0.1:39882/', backend_image='be:1', sysbox_image='sb:1',
            observation_image='tg:1')


def test_release_manifest_holds_only_what_an_operator_would_type():
    release = worker_bundle.release_manifest(**GOOD)
    assert release == {'schema': 'sysfield.worker-release.v1', 'release': 'unknown', 'control_url': 'http://10.0.0.1:39882',
                       'images': {'backend': 'be:1', 'sysbox': 'sb:1', 'observation_source': 'tg:1'}}


def test_release_manifest_refuses_empty_or_malformed_values():
    for key, bad in (('backend_image', ''), ('sysbox_image', 'a b'), ('observation_image', ''),
                     ('control_url', 'gateway:39882')):
        with pytest.raises(ValueError):
            worker_bundle.release_manifest(**{**GOOD, key: bad})


def test_bundle_carries_release_json_and_stays_reproducible():
    release = worker_bundle.release_manifest(**GOOD)
    first, second = worker_bundle.build(release), worker_bundle.build(release)
    assert first == second
    with tarfile.open(fileobj=io.BytesIO(first), mode='r:gz') as archive:
        stored = json.loads(archive.extractfile('release.json').read())
    assert stored == release


def test_bundle_without_a_release_has_no_release_json():
    assert 'release.json' not in names()


def test_release_manifest_records_which_source_the_control_plane_is_on():
    assert worker_bundle.release_manifest(**GOOD, release='v2026.11-3-gabc123')['release'] == 'v2026.11-3-gabc123'
