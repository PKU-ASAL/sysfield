#!/usr/bin/env python3
"""Download authorized archive chunks; resume only after verified checkpoints."""
import argparse
import json
import os
from pathlib import Path
import re
import urllib.error
import urllib.parse
import urllib.request

LINE_LIMIT=(64<<20)+8192
CHUNK_LIMIT=70<<20


def copy_chunk(source,target,expected_snapshot=None,previous_position=None):
    checkpoint=None;count=0;total=0;position=previous_position
    while True:
        line=source.readline(LINE_LIMIT+1)
        if not line:break
        if checkpoint is not None:raise ValueError('data after checkpoint')
        total+=len(line)
        if len(line)>LINE_LIMIT or not line.endswith(b'\n') or total>CHUNK_LIMIT:raise ValueError('export framing budget exceeded')
        frame=json.loads(line)
        if not isinstance(frame,dict):raise ValueError('invalid export envelope')
        if frame.get('type')=='event':
            seq,offset=frame.get('sequence'),frame.get('offset')
            if type(seq) is not int or type(offset) is not int or seq<=0 or offset<0:raise ValueError('invalid record position')
            current=(seq,offset)
            if position is not None and current<=position:raise ValueError('record position rewind')
            if not isinstance(frame.get('event'),dict) or not isinstance(frame.get('event_id'),str) or not frame['event_id']:raise ValueError('invalid event')
            position=current;count+=1
            if count>4096:raise ValueError('record budget exceeded')
        elif frame.get('type')=='checkpoint':
            if type(frame.get('complete')) is not bool or type(frame.get('count')) is not int or frame['count']!=count:raise ValueError('invalid checkpoint count')
            snap=frame.get('snapshot')
            if not isinstance(snap,dict) or type(snap.get('tail_sequence')) is not int or snap['tail_sequence']<=0 or type(snap.get('tail_bytes')) is not int or snap['tail_bytes']<0 or not isinstance(snap.get('prefix_digest'),str) or not re.fullmatch('[0-9a-f]{64}',snap['prefix_digest']):raise ValueError('invalid snapshot')
            if expected_snapshot is not None and snap!=expected_snapshot:raise ValueError('snapshot changed')
            cursor=frame.get('next_cursor','')
            if not isinstance(cursor,str) or len(cursor)>4096 or (not frame['complete'] and not cursor) or (frame['complete'] and cursor):raise ValueError('invalid checkpoint continuation')
            if not frame['complete'] and count==0:raise ValueError('checkpoint made no progress')
            checkpoint=frame
        else:raise ValueError('unknown export envelope')
        target.write(line)
    if checkpoint is None:raise ValueError('missing final checkpoint')
    return checkpoint,position


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args,**kwargs):raise ValueError('export redirect refused')


def download(base,assignment,token_file,output,generation=None):
    if generation is not None and (type(generation) is not int or generation<0):raise ValueError("invalid generation")
    parsed=urllib.parse.urlsplit(base)
    if parsed.scheme not in ('http','https') or not parsed.netloc or parsed.username or parsed.password or parsed.query or parsed.fragment or parsed.path not in ('','/'):
        raise ValueError('base URL must be an HTTP(S) origin without credentials')
    if not re.fullmatch('[A-Za-z0-9_-]+',assignment):raise ValueError('invalid assignment')
    origin=base.rstrip('/');output=Path(output)
    config={'origin':origin,'assignment':assignment,'format':'sysfield-archive-worker-chunks-v1'}
    if generation is not None:config['generation']=generation
    if output.is_symlink():raise ValueError('export directory must not be a symlink')
    if not output.exists():
        if not output.parent.is_dir():raise ValueError('export parent must already exist')
        output.mkdir(mode=0o700)
        with (output/'export.json').open('x') as f:os.chmod(f.name,0o600);json.dump(config,f);f.flush();os.fsync(f.fileno())
    if not output.is_dir() or (output/'export.json').is_symlink():raise ValueError('invalid export metadata path')
    if json.loads((output/'export.json').read_text())!=config:raise ValueError('export directory belongs to a different request')
    output.chmod(0o700)
    for directory in (output,output.parent):
        fd=os.open(directory,os.O_RDONLY|os.O_DIRECTORY)
        try:os.fsync(fd)
        finally:os.close(fd)
    chunks=sorted(output.glob('chunk-*.ndjson'));cursor='';snapshot=None;position=None;count=0
    for index,p in enumerate(chunks):
        if p.name!=f'chunk-{index:08d}.ndjson' or p.is_symlink():raise ValueError('invalid chunk inventory')
        with p.open('rb') as source,open(os.devnull,'wb') as sink:cp,position=copy_chunk(source,sink,snapshot,position)
        snapshot=cp['snapshot'];count+=cp['count'];cursor=cp.get('next_cursor','')
        if cp['complete']:
            if index!=len(chunks)-1:raise ValueError('chunks after completed snapshot')
            return {'complete':True,'chunks':len(chunks),'records':count}
    token=Path(token_file).read_text().strip()
    if not token or '\n' in token or '\r' in token:raise ValueError('invalid token file')
    opener=urllib.request.build_opener(NoRedirect())
    for index in range(len(chunks),100000):
        params={'generation':str(generation)} if generation is not None else {}
        if cursor:params['cursor']=cursor
        query=urllib.parse.urlencode(params)
        url=origin+'/v1/assignments/'+assignment+'/observations/export'+('?' +query if query else '')
        req=urllib.request.Request(url,headers={'Authorization':'Bearer '+token})
        part=output/(f'chunk-{index:08d}.partial');target=output/(f'chunk-{index:08d}.ndjson')
        created=False
        try:
            with part.open('xb') as stream:
                created=True
                os.chmod(part,0o600)
                with opener.open(req,timeout=35) as response:
                    if response.headers.get_content_type()!='application/x-ndjson':raise ValueError('unexpected export content type')
                    cp,newposition=copy_chunk(response,stream,snapshot,position)
                stream.flush();os.fsync(stream.fileno())
            if target.exists():raise ValueError('chunk already exists')
            part.rename(target)
            fd=os.open(output,os.O_RDONLY|os.O_DIRECTORY)
            try:os.fsync(fd)
            finally:os.close(fd)
        finally:
            if created and part.exists():part.unlink()
        count+=cp['count'];snapshot=cp['snapshot'];position=newposition
        if cp['complete']:return {'complete':True,'chunks':index+1,'records':count}
        nextcursor=cp['next_cursor']
        if nextcursor==cursor:raise ValueError('export cursor did not advance')
        cursor=nextcursor
    raise ValueError('export chunk safety limit reached; retained completed chunks')


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--base-url',required=True);p.add_argument('--assignment',required=True);p.add_argument('--token-file',type=Path,required=True);p.add_argument('--output',type=Path,required=True);p.add_argument('--generation',type=int,help='Explicit current or historical generation (kept on every chunk)')
    a=p.parse_args()
    try:print(json.dumps(download(a.base_url,a.assignment,a.token_file,a.output,a.generation)))
    except urllib.error.HTTPError as e:p.exit(1,f'export HTTP {e.code}; completed chunks retained\n')
    except (OSError,ValueError) as e:p.exit(1,f'export failed: {type(e).__name__}; completed chunks retained\n')

if __name__=='__main__':main()
