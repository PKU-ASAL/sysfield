"""Bounded authorized gateway readers; reports never include cookies or bodies."""
import copy
import http.cookiejar
import json
import math
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

PAGE_BYTES=(1<<20)+4096


def reader_for(client,assignment):
    # Snapshot before threads start. Each opener owns independent mutable cookies.
    jar=http.cookiejar.CookieJar()
    for handler in client.transport._opener.handlers:
        if isinstance(handler,urllib.request.HTTPCookieProcessor):
            for cookie in handler.cookiejar:jar.set_cookie(copy.copy(cookie))
    opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    base=client.base_url+f'/v1/assignments/{assignment}/observations/stream?'
    def fetch(query,timeout):
        with opener.open(base+urllib.parse.urlencode(query),timeout=timeout) as response:
            body=response.read(PAGE_BYTES+1)
            if len(body)>PAGE_BYTES:raise ValueError('gateway page exceeds budget')
            return json.loads(body),len(body)
    return fetch


def reason(error):
    return 'HTTP'+str(error.code) if isinstance(error,urllib.error.HTTPError) else type(error).__name__


def traverse(fetch,assignment,topology,start,end,select,samples,*,deadline,clock=time.monotonic):
    query={'start':str(start),'end':str(end),'limit':'200','event_type':'process_exec'}
    found=set();cursors=set()
    for page in range(64):
        began=clock();size=0;error=None
        try:
            if began>=deadline:raise TimeoutError('traversal deadline')
            payload,size=fetch(query,min(5,deadline-began))
            if clock()>=deadline:raise TimeoutError('traversal deadline')
            data=payload.get('data');pagination=payload.get('pagination')
            if payload.get('status')!='success' or not isinstance(data,dict) or data.get('resultType')!='streams' or not isinstance(data.get('result'),list) or not isinstance(pagination,dict) or type(pagination.get('has_more')) is not bool:raise ValueError('malformed gateway page')
            for stream in data['result']:
                labels=stream.get('stream');values=stream.get('values')
                if not isinstance(labels,dict) or labels.get('topology')!=topology or labels.get('event_type')!='process_exec' or not isinstance(values,list):raise ValueError('gateway scope mismatch')
                for pair in values:
                    if not isinstance(pair,list) or len(pair)!=2 or not all(isinstance(v,str) for v in pair) or not pair[0].isdigit() or not start<=int(pair[0])<end:raise ValueError('invalid gateway record')
                    value=select(json.loads(pair[1]))
                    if value is not None:found.add(value)
            if not pagination['has_more']:return found
            cursor=pagination.get('next_cursor')
            if not isinstance(cursor,str) or not cursor or len(cursor)>2048 or cursor in cursors:raise ValueError('invalid gateway cursor')
            cursors.add(cursor);query={'event_type':'process_exec','cursor':cursor}
        except Exception as caught:
            error=reason(caught);raise
        finally:
            samples.append({'page':page,'seconds':clock()-began,'bytes':size,'error':error})
    raise ValueError('gateway traversal page budget')


def summarize(samples):
    values=sorted(s['seconds'] for s in samples if s['error'] is None);failures={}
    for sample in samples:
        if sample['error']:failures[sample['error']]=failures.get(sample['error'],0)+1
    result={'samples':len(samples),'successful_samples':len(values),'failures':failures,'failure_rate':(len(samples)-len(values))/len(samples) if samples else None,'quantile_scope':'successful pages only'}
    for name,q in [('p50',.5),('p95',.95),('p99',.99)]:result[name+'_seconds']=values[max(0,math.ceil(len(values)*q)-1)] if values else None
    return result


class ConcurrentReaders:
    def __init__(self,teams,start):
        self.stop=threading.Event();self.readers=[];self.threads=[];self.start=start
        for team_index,team in enumerate(teams):
            for reader in range(2):
                entry={'team':team_index,'reader':reader,'pages':[],'traversals':0,'failures':{},'active_started':None,'active_stopped':None}
                fetch=reader_for(team.client,team.assignment)
                self.readers.append(entry)
                self.threads.append(threading.Thread(target=self.run,args=(entry,fetch,team),daemon=True))
    def run(self,entry,fetch,team):
        entry['active_started']=time.monotonic();deadline=entry['active_started']+90
        try:
            for _ in range(180):
                if self.stop.is_set() or time.monotonic()>=deadline:break
                try:traverse(fetch,team.assignment,team.topology,self.start,time.time_ns(),lambda _:None,entry['pages'],deadline=min(deadline,time.monotonic()+30))
                except Exception as error:
                    label=reason(error);entry['failures'][label]=entry['failures'].get(label,0)+1
                entry['traversals']+=1
                self.stop.wait(.5)
        finally:entry['active_stopped']=time.monotonic()
    def begin(self):
        for thread in self.threads:thread.start()
    def finish(self):
        self.stop.set();deadline=time.monotonic()+35
        for thread in self.threads:thread.join(max(0,deadline-time.monotonic()))
        assert not any(t.is_alive() for t in self.threads),'gateway reader failed to stop within bound'
        for entry in self.readers:entry['summary']=summarize(entry['pages'])
        return self.readers
