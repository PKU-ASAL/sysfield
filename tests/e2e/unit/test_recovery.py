import importlib
from pathlib import Path
import tarfile
import io
import pytest
ROOT=Path(__file__).resolve().parents[3]

def helper():
    assert (ROOT/'tests/e2e/harness/recovery.py').exists(),'recovery harness missing'
    return importlib.import_module('tests.e2e.harness.recovery')

def test_archive_restore_rejects_escape_before_extracting(tmp_path):
    archive=tmp_path/'state.tar'
    with tarfile.open(archive,'w') as tar:
        info=tarfile.TarInfo('../outside');info.size=1;tar.addfile(info,io.BytesIO(b'x'))
    with pytest.raises(ValueError):
        helper().extract_state(archive,tmp_path/'target')
    assert not (tmp_path/'outside').exists()

def test_restore_to_existing_data_is_rejected(tmp_path):
    target=tmp_path/'target';target.mkdir()
    with pytest.raises(ValueError,match='exists'):
        helper().extract_state(tmp_path/'missing.tar',target)

def test_rebuild_loki_resets_offsets_but_preserves_events_and_times(tmp_path):
    root=tmp_path/'observations';folder=root/'cf-test';folder.mkdir(parents=True)
    event=folder/'events-1.jsonl';event.write_text('fixture')
    (folder/'events-1.jsonl.loki-offset').write_text('7')
    (folder/'events-1.jsonl.loki-time').write_text('123')
    helper().reset_loki_checkpoints(root)
    assert event.read_text()=='fixture'
    assert not (folder/'events-1.jsonl.loki-offset').exists()
    assert (folder/'events-1.jsonl.loki-time').read_text()=='123'


def test_archive_restore_preserves_numeric_owner(tmp_path):
    import os
    if os.geteuid()!=0:pytest.skip('mixed ownership requires root; covered by privileged recovery E2E')
    archive=tmp_path/'state.tar'
    with tarfile.open(archive,'w') as tar:
        info=tarfile.TarInfo('identity');info.size=1;info.uid=10001;info.gid=10001;info.mode=0o600
        tar.addfile(info,io.BytesIO(b'x'))
    helper().extract_state(archive,tmp_path/'target')
    status=(tmp_path/'target/identity').stat()
    assert (status.st_uid,status.st_gid)==(10001,10001)
    assert status.st_mode & 0o777 == 0o600


def test_restore_preserves_valid_internal_relative_symlink(tmp_path):
    archive=tmp_path/'state.tar'
    with tarfile.open(archive,'w') as tar:
        item=tarfile.TarInfo('identity');item.size=1;tar.addfile(item,io.BytesIO(b'x'))
        link=tarfile.TarInfo('current');link.type=tarfile.SYMTYPE;link.linkname='identity';tar.addfile(link)
    helper().extract_state(archive,tmp_path/'target')
    assert (tmp_path/'target/current').is_symlink()
    assert (tmp_path/'target/current').read_bytes()==b'x'


def test_restore_into_empty_mount_root_requires_explicit_opt_in(tmp_path):
    archive=tmp_path/'state.tar'
    with tarfile.open(archive,'w') as tar:
        item=tarfile.TarInfo('identity');item.size=1;tar.addfile(item,io.BytesIO(b'x'))
    target=tmp_path/'target';target.mkdir()
    helper().extract_state(archive,target,existing_empty=True)
    assert (target/'identity').read_bytes()==b'x'
    with pytest.raises(ValueError,match='not empty'):
        helper().extract_state(archive,target,existing_empty=True)


def test_restore_rejects_symlink_even_with_empty_opt_in(tmp_path):
    real=tmp_path/'real';real.mkdir()
    link=tmp_path/'link';link.symlink_to(real,target_is_directory=True)
    with pytest.raises(ValueError,match='symlink'):
        helper().extract_state(tmp_path/'missing.tar',link,existing_empty=True)
