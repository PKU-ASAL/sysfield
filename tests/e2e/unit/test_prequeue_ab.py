import pytest
from tests.e2e.test_prequeue_ab import stats_summary, noise_script


def test_stats_are_cumulative_and_no_negative_reset_is_accepted():
    out=stats_summary([{'cpu':1000000000,'memory':10},{'cpu':3000000000,'memory':30}],10)
    assert out['cpu_seconds']==2 and out['average_cpu_cores']==.2 and out['sampled_memory_peak_bytes']==30
    with pytest.raises(ValueError):stats_summary([{'cpu':3,'memory':1},{'cpu':2,'memory':1}],1)


def test_noise_generator_has_fixed_bound_and_marker_validation():
    script=noise_script('cfnoise-abcdef')
    assert '10000' in script and 'sleep 0.1' in script and '% 30' in script
    with pytest.raises(ValueError):noise_script('bad;command')


def test_unrelated_scan_is_bounded_and_detects_chunk_boundary(tmp_path):
    from tests.e2e.test_prequeue_ab import unrelated_absent
    folder=tmp_path/'cf-own';folder.mkdir();path=folder/'events-1.jsonl'
    marker='cfnoise-abcdef'
    path.write_bytes(b'x'*((1<<20)-3)+marker.encode()+b'\n')
    assert not unrelated_absent(tmp_path,marker)
    assert unrelated_absent(tmp_path,'cfnoise-other')


def test_missing_samples_cannot_be_zero_cpu_success():
    with pytest.raises(ValueError):stats_summary([],30)
    with pytest.raises(ValueError):stats_summary([{'cpu':1,'memory':1}],30)
