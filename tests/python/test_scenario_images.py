import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import pytest
SCRIPTS = Path(__file__).resolve().parents[2] / 'scripts'
sys.path.insert(0, str(SCRIPTS))
import scenario_images
import lib

def bundle(tmp_path):
    (tmp_path/'build').mkdir()
    (tmp_path/'build/Dockerfile').write_text('FROM alpine:3.20\n')
    (tmp_path/'build/images.json').write_text(json.dumps({'version':1,'images':[{'tag':'test:v1','context':'build','dockerfile':'build/Dockerfile'}],'required_images':['test:v1']}))
    return tmp_path

def test_no_manifest_is_backward_compatible(tmp_path, monkeypatch):
    monkeypatch.setattr(subprocess,'run',lambda *a,**k:pytest.fail('unexpected docker call'))
    scenario_images.prepare_images(tmp_path)

def test_build_failure_stops_before_publish(tmp_path, monkeypatch):
    def fail(*a,**k):raise subprocess.CalledProcessError(1,a[0])
    monkeypatch.setattr(subprocess,'run',fail)
    with pytest.raises(subprocess.CalledProcessError):scenario_images.prepare_images(bundle(tmp_path))

def test_escape_rejected_before_build(tmp_path,monkeypatch):
    b=bundle(tmp_path)
    p=b/'build/images.json';d=json.loads(p.read_text());d['images'][0]['context']='../outside';p.write_text(json.dumps(d))
    monkeypatch.setattr(subprocess,'run',lambda *a,**k:pytest.fail('docker called before validation'))
    with pytest.raises(ValueError):scenario_images.prepare_images(b)

def test_build_files_not_uploaded(tmp_path):
    b=bundle(tmp_path);(b/'sysbox').mkdir();(b/'sysbox/field.sysbox.hcl').write_text('test')
    files=lib.read_scenario_bundle(b)
    assert files and not any(p.startswith('build/') for p in files)

def test_artifact_escape_rejected_before_build(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    p = b/'build/images.json'
    d = json.loads(p.read_text())
    d['artifacts'] = [{'image':'test:v1','source':'/probe','destination':'../escape'}]
    p.write_text(json.dumps(d))
    monkeypatch.setattr(subprocess, 'run', lambda *a, **k: pytest.fail('docker called before validation'))
    with pytest.raises(ValueError):
        scenario_images.prepare_images(b)


def test_missing_runtime_image_pulled(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    calls = []
    def run(argv, **kwargs):
        calls.append(argv)
        return subprocess.CompletedProcess(argv, 1 if argv[1:3] == ['image', 'inspect'] else 0)
    monkeypatch.setattr(subprocess, 'run', run)
    scenario_images.prepare_images(b)
    assert calls[-1] == ['docker', 'pull', '--platform', 'linux/amd64', 'test:v1']


def test_invalid_required_image_rejected_before_build(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    p = b/'build/images.json'
    d = json.loads(p.read_text());d['required_images'] = ['--help']
    p.write_text(json.dumps(d))
    monkeypatch.setattr(subprocess, 'run', lambda *a, **k: pytest.fail('docker called before validation'))
    with pytest.raises(ValueError):
        scenario_images.prepare_images(b)

def test_build_args_are_separate_argv(tmp_path, monkeypatch):
    b = bundle(tmp_path); p=b/'build/images.json'; d=json.loads(p.read_text()); d['images'][0]['args']={'BASE_IMAGE':'alpine:3.20'}; p.write_text(json.dumps(d))
    calls=[]
    monkeypatch.setattr(subprocess,'run',lambda argv,**kw: (calls.append(argv) or subprocess.CompletedProcess(argv,0)))
    scenario_images.prepare_images(b)
    assert '--build-arg' in calls[0] and 'BASE_IMAGE=alpine:3.20' in calls[0]

def test_build_args_invalid_before_build(tmp_path, monkeypatch):
    b = bundle(tmp_path); p=b/'build/images.json'; d=json.loads(p.read_text()); d['images'][0]['args']={'BAD-NAME':'x'}; p.write_text(json.dumps(d))
    monkeypatch.setattr(subprocess,'run',lambda *a,**k:pytest.fail('unexpected docker call'))
    with pytest.raises(ValueError): scenario_images.prepare_images(b)


def test_registry_manifest_only_pulls_missing_pinned_images(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    ref = 'ghcr.io/example/scenario@sha256:' + 'a' * 64
    (b / 'build/images.json').write_text(json.dumps({
        'version': 1, 'images': [], 'required_images': [ref], 'artifacts': [],
    }))
    calls = []
    def run(argv, **kwargs):
        calls.append(argv)
        return subprocess.CompletedProcess(argv, 1 if argv[1:3] == ['image', 'inspect'] else 0)
    monkeypatch.setattr(subprocess, 'run', run)
    monkeypatch.setattr(subprocess, 'check_output', lambda *a, **k: pytest.fail('registry deployment must not extract artifacts'))
    scenario_images.prepare_images(b)
    assert calls == [
        ['docker', 'image', 'inspect', ref],
        ['docker', 'pull', '--platform', 'linux/amd64', ref],
    ]


def test_explicit_source_manifest_selects_authoring_build(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    (b / 'build/images.json').rename(b / 'build/images.source.json')
    (b / 'build/images.json').write_text(json.dumps({'version': 1, 'images': [], 'required_images': []}))
    calls = []
    monkeypatch.setattr(subprocess, 'run', lambda argv, **kw: (calls.append(argv) or subprocess.CompletedProcess(argv, 0)))
    scenario_images.prepare_images(b)
    assert calls == []
    scenario_images.prepare_images(b, manifest_name='build/images.source.json')
    assert calls[0][1] == 'build'
    assert '-t' in calls[0] and 'test:v1' in calls[0]


def test_explicit_manifest_escape_rejected_before_docker(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    monkeypatch.setattr(subprocess, 'run', lambda *a, **k: pytest.fail('unexpected Docker call'))
    with pytest.raises(ValueError, match='escapes scenario'):
        scenario_images.prepare_images(b, manifest_name='../outside.json')


def test_explicit_missing_manifest_is_not_silent(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    monkeypatch.setattr(subprocess, 'run', lambda *a, **k: pytest.fail('unexpected Docker call'))
    with pytest.raises(ValueError, match='missing image manifest'):
        scenario_images.prepare_images(b, manifest_name='build/images.missing.json')


def test_registry_pull_failure_never_falls_back_to_source_build(tmp_path, monkeypatch):
    b = bundle(tmp_path)
    ref = 'ghcr.io/example/scenario@sha256:' + 'b' * 64
    (b / 'build/images.json').write_text(json.dumps({'version': 1, 'images': [], 'required_images': [ref]}))
    calls = []
    def run(argv, **kwargs):
        calls.append(argv)
        if argv[1] == 'pull':
            raise subprocess.CalledProcessError(1, argv)
        return subprocess.CompletedProcess(argv, 1)
    monkeypatch.setattr(subprocess, 'run', run)
    with pytest.raises(subprocess.CalledProcessError):
        scenario_images.prepare_images(b)
    assert [argv[1] for argv in calls] == ['image', 'pull']
