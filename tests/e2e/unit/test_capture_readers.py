import pytest
from tests.e2e.harness.capture_readers import traverse, summarize


def test_traversal_fixes_end_and_follows_cursor_without_time_parameters():
    queries=[];samples=[]
    def fetch(query,timeout):
        queries.append(query)
        payload={'status':'success','data':{'resultType':'streams','result':[]},'pagination':{'has_more':len(queries)==1,'next_cursor':'signed'}}
        return payload,100
    assert traverse(fetch,'a','cf-a',1,5,lambda event:None,samples,deadline=100,clock=lambda:0)==set()
    assert queries[0]['end']=='5' and queries[1]=={'event_type':'process_exec','cursor':'signed'}
    assert len(samples)==2 and all(s['bytes']==100 for s in samples)


def test_failed_read_is_recorded_and_never_empty_success():
    samples=[]
    def fetch(*args):raise TimeoutError('private')
    with pytest.raises(TimeoutError):traverse(fetch,'a','cf-a',1,5,lambda e:None,samples,deadline=100,clock=lambda:0)
    assert samples[0]['error']=='TimeoutError' and 'private' not in str(samples)
    assert summarize(samples)['successful_samples']==0


def test_quantiles_include_sample_count_and_exclude_errors():
    result=summarize([{'seconds':x,'bytes':1,'error':None} for x in [1,2,3,4]]+[{'seconds':10,'bytes':0,'error':'HTTP503'}])
    assert result['successful_samples']==4 and result['p50_seconds']==2 and result['p99_seconds']==4
    assert result['failures']=={'HTTP503':1}


def test_scope_mismatch_and_cursor_loop_fail_closed():
    samples=[]
    def foreign(*args):return {'status':'success','data':{'resultType':'streams','result':[{'stream':{'topology':'cf-other','event_type':'process_exec'},'values':[]}]},'pagination':{'has_more':False}},100
    with pytest.raises(ValueError):traverse(foreign,'a','cf-a',1,5,lambda e:None,samples,deadline=10,clock=lambda:0)
    def repeated(*args):return {'status':'success','data':{'resultType':'streams','result':[]},'pagination':{'has_more':True,'next_cursor':'same'}},100
    with pytest.raises(ValueError):traverse(repeated,'a','cf-a',1,5,lambda e:None,[],deadline=10,clock=lambda:0)


def test_cookie_readers_have_independent_jars():
    import urllib.request
    import http.cookiejar
    from types import SimpleNamespace
    from tests.e2e.harness.capture_readers import reader_for
    jar=http.cookiejar.CookieJar();opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    client=SimpleNamespace(base_url='http://fixture',transport=SimpleNamespace(_opener=opener))
    first=reader_for(client,'a');second=reader_for(client,'a')
    first_opener=first.__closure__[1].cell_contents
    second_opener=second.__closure__[1].cell_contents
    assert first_opener is not second_opener
