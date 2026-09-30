from pathlib import Path
import sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
import cleanup


def reset(*args, **kwargs):
    assert hasattr(cleanup, 'archive_and_wait'), 'reset must use the authenticated lifecycle API'
    return cleanup.archive_and_wait(*args, **kwargs)


def test_empty_instance_does_not_mutate_other_resources():
    calls=[]
    def request(url, method='GET', **kw):
        calls.append((url, method))
        return {'campaigns': []}
    assert reset('http://instance-a', request=request) == []
    assert calls == [('http://instance-a/v1/campaigns', 'GET')]


def test_only_exact_inventory_ids_are_archived():
    calls=[]
    def request(url, method='GET', **kw):
        assert kw['authenticated']
        calls.append((url, method))
        return {'campaigns': [{'id': 'owned', 'cleanup_state': 'complete'}]}
    assert reset('http://instance-a', request=request) == ['owned']
    assert [u for u,m in calls if m=='POST'] == ['http://instance-a/v1/campaigns/owned/archive']


def test_invalid_inventory_aborts_before_first_mutation():
    calls=[]
    def request(url, method='GET', **kw):
        calls.append(method)
        return {'campaigns': [{'id': 'owned'}, {'id': '../other'}]}
    with pytest.raises(ValueError):
        reset('http://instance-a', request=request)
    assert calls == ['GET']


def test_failed_archive_does_not_erase_metadata():
    def request(url, method='GET', **kw):
        if method=='POST': raise RuntimeError('provider unavailable')
        return {'campaigns': [{'id': 'owned'}]}
    with pytest.raises(RuntimeError, match='provider unavailable'):
        reset('http://instance-a', request=request)


def test_pending_cleanup_cannot_report_success():
    def request(url, method='GET', **kw):
        return {'campaigns': [{'id': 'owned', 'cleanup_state': 'pending'}]}
    with pytest.raises(TimeoutError):
        reset('http://instance-a', request=request, timeout=0)


def test_no_destructive_prefix_fallback_remains():
    for name in ('cleanup.py', 'campaign.py', 'scenario.py'):
        text=(ROOT/'scripts'/name).read_text()
        assert 'sysbox_list_topologies(' not in text
        assert 'TRUNCATE' not in text
        assert 'db_delete_campaign(' not in text


def test_instance_reset_requires_matching_admin_identity():
    assert hasattr(cleanup, 'verify_instance')
    calls=[]
    def request(url,**kwargs):
        calls.append(url)
        return {'instance_id':'other'}
    with pytest.raises(ValueError,match='instance'):
        cleanup.verify_instance('https://platform.example','selected',runtime_id='local',request=request)
    assert calls==['https://platform.example/v1/platform/instance']


def test_same_project_on_another_host_is_not_the_selected_container():
    assert hasattr(cleanup, 'verify_instance')
    def request(url, **kwargs):return {'instance_id':'cyberfield','runtime_id':'other-host'}
    with pytest.raises(ValueError,match='instance'):
        cleanup.verify_instance('https://wrong.example','cyberfield',runtime_id='local-host',request=request)
