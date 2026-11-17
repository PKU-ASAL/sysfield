"""The worker bundle: what a worker host needs from this repository, and no more."""
import importlib.util
import io
import subprocess
import sys
import tarfile
from pathlib import Path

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
