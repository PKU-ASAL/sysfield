"""Prepare scenario images; select a source-build manifest explicitly when needed."""
from __future__ import annotations
import fcntl
import base64
import tempfile
import json
from pathlib import Path
import re
import subprocess


def inside(root: Path, value: str) -> Path:
    path = (root / value).resolve()
    if not path.is_relative_to(root.resolve()):
        raise ValueError(f'build path escapes scenario: {value}')
    return path


def _prepare_images(bundle: Path, manifest_name: str = 'build/images.json') -> None:
    manifest = inside(bundle, manifest_name)
    if not manifest.is_file():
        return
    data = json.loads(manifest.read_text(encoding='utf-8'))
    if data.get('version') != 1:
        raise ValueError('unsupported image build manifest version')
    entries = data['images']
    # Validate all input before executing any Docker operation.
    plans = []
    for item in entries:
        context = inside(bundle, item['context'])
        dockerfile = inside(bundle, item['dockerfile'])
        if not context.is_dir() or not dockerfile.is_file():
            raise ValueError(f'missing image build input: {item["tag"]}')
        if not re.fullmatch(r'[a-z0-9][a-z0-9._/:@-]*', item['tag']):
            raise ValueError('invalid image tag')
        args = item.get('args', {})
        if not isinstance(args, dict) or any(not re.fullmatch(r'[A-Z][A-Z0-9_]*', k) or not isinstance(v, str) or '\n' in v for k, v in args.items()):
            raise ValueError('invalid build arguments')
        plans.append((item['tag'], context, dockerfile, args))
    required = data.get('required_images', [])
    for tag in required:
        if not re.fullmatch(r'[a-z0-9][a-z0-9._/:@-]*', tag):
            raise ValueError('invalid required image tag')
    artifacts = []
    for artifact in data.get('artifacts', []):
        destination = inside(bundle, artifact['destination'])
        if destination == manifest.resolve() or destination.is_dir():
            raise ValueError('invalid artifact destination')
        artifacts.append((artifact, destination))
    for tag, context, dockerfile, args in plans:
        print(f'[images] build {tag}', flush=True)
        # Docker pulls missing FROM images automatically; existing layers use its cache.
        subprocess.run(['docker', 'build', '--platform', 'linux/amd64', '-t', tag,
                        '-f', str(dockerfile), *[a for k, v in sorted(args.items()) for a in ['--build-arg', k + '=' + v]], str(context)], check=True)
    for tag in required:
        found = subprocess.run(['docker', 'image', 'inspect', tag], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL).returncode == 0
        if not found:
            subprocess.run(['docker', 'pull', '--platform', 'linux/amd64', tag], check=True)

    for artifact, destination in artifacts:
        cid = subprocess.check_output(['docker', 'create', artifact['image'], '/probe'], text=True).strip()
        try:
            with tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / 'artifact'
                subprocess.run(['docker', 'cp', cid + ':' + artifact['source'], str(output)], check=True)
                destination.parent.mkdir(parents=True, exist_ok=True)
                with tempfile.NamedTemporaryFile(dir=destination.parent, delete=False) as staged:
                    staged.write(base64.b64encode(output.read_bytes()) + b'\n')
                Path(staged.name).replace(destination)
        finally:
            subprocess.run(['docker', 'rm', '-v', cid], check=True, stdout=subprocess.DEVNULL)


def prepare_images(bundle: Path, manifest_name: str = 'build/images.json') -> None:
    bundle = bundle.resolve()
    manifest = inside(bundle, manifest_name)
    if not manifest.is_file():
        if manifest_name != 'build/images.json':
            raise ValueError(f'missing image manifest: {manifest_name}')
        return
    with (bundle / 'build' / '.prepare.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        _prepare_images(bundle, manifest_name)


if __name__ == '__main__':
    import argparse
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('bundle', type=Path)
    parser.add_argument('--manifest', default='build/images.json',
                        help='Scenario-relative manifest; use build/images.source.json for source builds')
    args = parser.parse_args()
    prepare_images(args.bundle, manifest_name=args.manifest)
