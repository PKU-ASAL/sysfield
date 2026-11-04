import io,json
import pytest
from scripts.observation_export import copy_chunk


def encode(*frames):return io.BytesIO(b''.join(json.dumps(f).encode()+b'\n' for f in frames))
EVENT={'type':'event','event_id':'id','sequence':1,'offset':0,'event':{'event_id':'id','n':1}}
SNAP={'tail_sequence':1,'tail_bytes':100,'prefix_digest':'f'*64}
CHECK={'type':'checkpoint','complete':False,'next_cursor':'next','count':1,'snapshot':SNAP}

def test_chunk_must_have_final_checkpoint():
    with pytest.raises(ValueError,match='checkpoint'):copy_chunk(encode(EVENT),io.BytesIO())

def test_chunk_checkpoint_is_distinct_from_snapshot_completion():
    out=io.BytesIO();cp,pos=copy_chunk(encode(EVENT,CHECK),out)
    assert cp['complete'] is False and cp['next_cursor']=='next' and pos==(1,0)
    assert out.getvalue().endswith(b'\n')

def test_rejects_bad_count_and_trailing_data():
    for frames in [(EVENT,dict(CHECK,count=2)),(EVENT,CHECK,EVENT)]:
        with pytest.raises(ValueError):copy_chunk(encode(*frames),io.BytesIO())

def test_rejects_snapshot_change_and_position_rewind():
    with pytest.raises(ValueError):copy_chunk(encode(EVENT,CHECK),io.BytesIO(),expected_snapshot=dict(SNAP,tail_bytes=99))
    with pytest.raises(ValueError):copy_chunk(encode(EVENT,CHECK),io.BytesIO(),previous_position=(1,1))


def test_cli_retains_only_completed_chunks_and_resumes(tmp_path):
    import threading
    from http.server import BaseHTTPRequestHandler,HTTPServer
    from scripts.observation_export import download
    from urllib.parse import urlsplit,parse_qs
    fail=[True];requests=[]
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            assert self.headers['Authorization']=='Bearer fixture'
            cursor=parse_qs(urlsplit(self.path).query).get('cursor',[''])[0];requests.append(cursor)
            self.send_response(200);self.send_header('Content-Type','application/x-ndjson');self.end_headers()
            if not cursor:
                frames=(EVENT,CHECK)
            else:
                event=dict(EVENT,event_id='id2',offset=50)
                frames=(event,) if fail[0] else (event,dict(CHECK,complete=True,next_cursor=''))
            self.wfile.write(encode(*frames).read())
        def log_message(self,*args):pass
    server=HTTPServer(('127.0.0.1',0),Handler);thread=threading.Thread(target=server.serve_forever);thread.start()
    token=tmp_path/'token';token.write_text('fixture');output=tmp_path/'export'
    try:
        with pytest.raises(ValueError,match='checkpoint'):download('http://127.0.0.1:'+str(server.server_port),'assign-a',token,output)
        assert len(list(output.glob('*.ndjson')))==1
        assert not list(output.glob('*.partial'))
        fail[0]=False
        result=download('http://127.0.0.1:'+str(server.server_port),'assign-a',token,output)
        assert result=={'complete':True,'chunks':2,'records':2}
        assert requests==['','next','next']
    finally:server.shutdown();thread.join();server.server_close()


def test_empty_incomplete_checkpoint_is_not_progress():
    with pytest.raises(ValueError,match='progress'):copy_chunk(encode(dict(CHECK,count=0)),io.BytesIO())


def test_cli_generation_is_bound_to_every_request_and_resume_metadata(tmp_path):
    import threading
    from http.server import BaseHTTPRequestHandler, HTTPServer
    from urllib.parse import urlsplit, parse_qs
    from scripts.observation_export import download
    requests = []
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            query = parse_qs(urlsplit(self.path).query)
            requests.append(query)
            assert query['generation'] == ['0']
            assert self.headers['Authorization'] == 'Bearer fixture'
            frames = (EVENT, CHECK) if not query.get('cursor') else (dict(EVENT, offset=50), dict(CHECK, complete=True, next_cursor=''))
            self.send_response(200)
            self.send_header('Content-Type', 'application/x-ndjson')
            self.end_headers()
            self.wfile.write(encode(*frames).read())
        def log_message(self, *args): pass
    server = HTTPServer(('127.0.0.1', 0), Handler)
    thread = threading.Thread(target=server.serve_forever); thread.start()
    token = tmp_path/'token'; token.write_text('fixture')
    output = tmp_path/'export'; origin = f'http://127.0.0.1:{server.server_port}'
    try:
        assert download(origin, 'assign-a', token, output, 0) == {'complete': True, 'chunks': 2, 'records': 2}
        assert requests == [{'generation': ['0']}, {'generation': ['0'], 'cursor': ['next']}]
        assert download(origin, 'assign-a', token, output, 0)['complete']
        assert len(requests) == 2
        with pytest.raises(ValueError, match='different request'):
            download(origin, 'assign-a', token, output, 1)
        with pytest.raises(ValueError, match='invalid generation'):
            download(origin, 'assign-a', token, output, -1)
    finally:
        server.shutdown(); thread.join(); server.server_close()
