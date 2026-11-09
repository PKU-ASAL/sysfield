#!/usr/bin/env python3
"""Continuously export L3 WAF/honeypot application logs, grouped by team name.
Standard library only. Run on the Docker host with access to its Docker daemon.
Does not modify containers, issue HTTP probes, or write the Tetragon archive.
"""
import argparse
import datetime as dt
import fcntl
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
import threading
import time
import unicodedata

SCENARIO = 'L3-manufacturing-prod-v2'
NODES = {'tengine', 'honeypot-office', 'honeypot-dev', 'honeypot-core',
         'honeypot-dmz', 'sl-pg', 'sl-detect', 'sl-luigi', 'sl-mgt'}
TABLES = ('mgt_detect_log_basic', 'mgt_detect_log_detail',
          'mgt_rule_detect_log_basic', 'mgt_rule_detect_log_detail',
          'mgt_event', 'mgt_rule_event', 'mgt_acl_ip_req_log',
          'mgt_wr_stat_log', 'mgt_audit_log', 'policy_records')
MAP_SQL = """SELECT row_to_json(x) FROM (
 SELECT a.id assignment_id,a.campaign_id,a.revision_id,g.generation,g.topology,
 e.match_id,s.team_id,t.name team_name,sc.metadata->>'version' scenario_version
 FROM assignments a JOIN scenarios sc ON sc.revision_id=a.revision_id
 JOIN assignment_generations g ON g.assignment_id=a.id
 JOIN match_environments e ON e.assignment_id=a.id AND e.campaign_id=a.campaign_id
 JOIN match_seats s ON s.match_id=e.match_id AND s.campaign_id=e.campaign_id AND s.role='red'
 JOIN campaign_teams t ON t.campaign_id=s.campaign_id AND t.team_id=s.team_id
 WHERE sc.metadata->>'name'='L3-manufacturing-prod-v2'
 ORDER BY a.campaign_id,s.team_id,a.id,g.generation) x"""
# Fixed allowlist: no keys, credentials, configs or arbitrary caller paths.
LIST_FILES = r'''set -eu
for f in /var/log/nginx/field-access.jsonl* /var/lib/honeypot/hits.jsonl* /tmp/service-main.log /tmp/service-aux.log /tmp/service-aux2.log; do
 [ -f "$f" ] && [ ! -L "$f" ] || continue
 printf '%s\t' "$f"
 stat -Lc '%d:%i\t%s' "$f"
done
'''
READ_FILE = r'''set -eu
file=$1; identity=$2; start=$3; count=$4
[ -f "$file" ] && [ ! -L "$file" ] || exit 71
exec 3< "$file"
fd=/proc/$$/fd/3
[ "$(stat -Lc '%d:%i' "$fd")" = "$identity" ] || exit 72
size=$(stat -Lc '%s' "$fd")
printf '%s\n' "$size"
head -c 64 "$fd" | od -An -tx1 | tr -d ' \n'
printf '\n'
tail -c +"$((start + 1))" "$fd" | head -c "$count"
'''
STOP = threading.Event()


def stamp():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def sha(data):
    return hashlib.sha256(data).hexdigest()


def slug(value):
    value = unicodedata.normalize('NFKC', value)
    value = ''.join(c if c.isalnum() or c in '-_.' else '_' for c in value)
    return value.strip('._')[:70] or 'unnamed-team'


def resource_id(value):
    if not re.fullmatch(r'[A-Za-z0-9_-]+', value):
        raise ValueError('invalid control-plane resource identity')
    return value


def fsync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write_bytes(path, data):
    with path.open('wb') as f:
        f.write(data)
        f.flush()
        os.fsync(f.fileno())


def atomic_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix='.tmp-', dir=path.parent)
    try:
        with os.fdopen(fd, 'w') as f:
            json.dump(data, f, ensure_ascii=False, indent=2)
            f.write('\n'); f.flush(); os.fsync(f.fileno())
        os.replace(tmp, path)
        fsync_dir(path.parent)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def checked_path(root, relative):
    rel = Path(relative)
    if rel.is_absolute() or '..' in rel.parts:
        raise ValueError('unsafe output path')
    p = root
    for part in rel.parts:
        p = p / part
        if p.is_symlink():
            raise ValueError('symlink in output path')
    return p


def docker(*args, limit=4 * 1024 * 1024):
    p = subprocess.run(['docker', *args], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=45)
    if p.returncode:
        raise RuntimeError(f'docker {args[0]} failed (exit {p.returncode}); source not acknowledged')
    if len(p.stdout) > limit:
        raise RuntimeError('response limit exceeded')
    return p.stdout


def sql_command(container, query):
    return ['exec', '-e', 'PGOPTIONS=-c default_transaction_read_only=on -c statement_timeout=60000 -c lock_timeout=5000',
            container, 'sh', '-c',
            'exec psql -X -qAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"', 'sh', query]


def ownership(platform_db, campaign=None):
    rows = [json.loads(x) for x in docker(*sql_command(platform_db, MAP_SQL)).splitlines()]
    result = {}
    for row in rows:
        if campaign and row['campaign_id'] != campaign:
            continue
        if row['topology'] in result:
            raise RuntimeError('ambiguous topology ownership; refusing attribution')
        result[row['topology']] = row
    return result


class Store:
    def __init__(self, root):
        self.root = root.resolve()
        self.root.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.lock = checked_path(self.root, '.collector.lock').open('a+')
        try:
            fcntl.flock(self.lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            self.lock.close()
            raise RuntimeError('another collector owns this output directory')
        self.lock.seek(0); self.lock.truncate(); self.lock.write(str(os.getpid())+'\n'); self.lock.flush()
        state_path = checked_path(self.root, '.state.json')
        self.state = json.loads(state_path.read_text()) if state_path.exists() else {
            'format': 1, 'teams': {}, 'streams': {}, 'databases': {}, 'views': {}, 'view_sizes': {}}
        if self.state.get('format') != 1:
            raise RuntimeError('unsupported state format')
        # Never silently reset a corrupt/missing checkpoint over existing chunks.
        if not state_path.exists() and any(p.is_dir() for p in self.root.iterdir()):
            raise RuntimeError('output has directories but no state; choose a new output or restore state')
        self.save()

    def save(self):
        atomic_json(checked_path(self.root, '.state.json'), self.state)

    def team(self, meta):
        key = meta['campaign_id'] + '/' + meta['team_id']
        if key not in self.state['teams']:
            name = slug(meta['team_name'])
            used = {v['directory'] for v in self.state['teams'].values()} | {'status.json', 'issues.jsonl'}
            if name in used or checked_path(self.root, name).exists():
                name += '__' + sha(key.encode())[:12]
            if name in used or checked_path(self.root, name).exists():
                raise RuntimeError('team directory collision')
            self.state['teams'][key] = {'directory': name, **meta}
            self.save()
        row = self.state['teams'][key]
        directory = checked_path(self.root, row['directory'])
        directory.mkdir(exist_ok=True)
        atomic_json(directory / 'team.json', {**{k:meta[k] for k in ('campaign_id','team_id','team_name')}, 'directory': row['directory'],
                    'note': 'environment owner; not proof of the human actor'})
        return row['directory']

    def chunk_dir(self, stream):
        return checked_path(self.root, stream['relative']) / 'chunks' / f"{stream['offset']:020d}"

    def recover(self, stream):
        """Commit already-renamed chunks after a crash, without rereading the source."""
        while self.chunk_dir(stream).exists():
            directory = self.chunk_dir(stream)
            meta = json.loads((directory / 'metadata.json').read_text())
            payload = (directory / 'records.log').read_bytes()
            if (meta['start'] != stream['offset'] or meta['stream_key'] != stream['key'] or
                    meta['end'] != meta['start'] + len(payload) or not payload or
                    sha(payload) != meta['sha256']):
                raise RuntimeError('committed chunk failed integrity check; refusing to advance')
            stream.update(offset=meta['end'], tail=meta['tail'], head=meta['head'])

    def commit(self, stream, payload, context, head):
        directory = self.chunk_dir(stream)
        directory.parent.mkdir(parents=True, exist_ok=True)
        if directory.exists():
            raise RuntimeError('unexpected chunk collision')
        previous = bytes.fromhex(stream.get('tail', ''))
        tail = (previous + payload)[-64:].hex()
        meta = {**context, 'stream_key': stream['key'], 'start': stream['offset'],
                'end': stream['offset']+len(payload), 'sha256': sha(payload),
                'head': head, 'tail': tail, 'captured_at': stamp()}
        tmp = Path(tempfile.mkdtemp(prefix='.pending-', dir=directory.parent))
        try:
            write_bytes(tmp / 'records.log', payload)
            write_bytes(tmp / 'metadata.json', (json.dumps(meta, ensure_ascii=False, indent=2)+'\n').encode())
            fsync_dir(tmp)
            os.rename(tmp, directory)
            fsync_dir(directory.parent)
        finally:
            if tmp.exists():
                shutil.rmtree(tmp)
        self.recover(stream)
        self.save()

    def register_view(self, stream, team, source):
        self.state['views'].setdefault(stream['relative'], {
            'relative': stream['relative'], 'stream_key': stream['key'],
            'output': team+'/'+source+'.jsonl', 'offset': 0})
        # Persist discovery before writing a chunk: recovery still works after
        # container deletion. Views are rebuildable; raw chunks are never edited.
        self.save()

    def render_views(self):
        for view in self.state['views'].values():
            while True:
                relative = view['relative']+'/chunks/'+f"{view['offset']:020d}"
                directory = checked_path(self.root, relative)
                if not directory.exists():
                    break
                meta = json.loads((directory/'metadata.json').read_text())
                payload = (directory/'records.log').read_bytes()
                if (meta['start'] != view['offset'] or meta['stream_key'] != view['stream_key'] or
                        meta['end'] != meta['start']+len(payload) or not payload or sha(payload) != meta['sha256']):
                    raise RuntimeError('view source chunk failed integrity check')
                target = checked_path(self.root, view['output'])
                acknowledged = self.state['view_sizes'].get(view['output'], 0)
                size = target.stat().st_size if target.exists() else 0
                if size < acknowledged:
                    raise RuntimeError('derived view is truncated; restore it before resuming')
                target.parent.mkdir(parents=True, exist_ok=True)
                with target.open('r+b' if target.exists() else 'w+b') as f:
                    # Undo only an unacknowledged derived append after a crash.
                    f.truncate(acknowledged); f.seek(acknowledged)
                    offset = meta['start']
                    attribution = {k: meta[k] for k in (
                        'campaign_id','team_id','team_name','assignment_id','generation','topology',
                        'match_id','revision_id','scenario_version','container_id','container_created','node')}
                    for row in payload.split(b'\n')[:-1]:
                        line = row+b'\n'
                        text = line.decode('utf-8', errors='replace').rstrip('\n')
                        try:
                            record = json.loads(text)
                        except (ValueError, TypeError):
                            record = {'message': text}
                        item = {'event_id': sha((relative+':'+str(offset)).encode()+line),
                                'attribution': attribution, 'source': meta['source'],
                                'captured_at': meta['captured_at'], 'source_path': meta['source_path'],
                                'source_offset': offset, 'raw_ref': relative+'/records.log', 'record': record}
                        f.write((json.dumps(item, ensure_ascii=False)+'\n').encode())
                        offset += len(line)
                    f.flush(); os.fsync(f.fileno())
                    self.state['view_sizes'][view['output']] = f.tell()
                fsync_dir(target.parent)
                view['offset'] = meta['end']
                self.save()


def parse_inventory(raw):
    files = []
    for line in raw.decode().splitlines():
        # GNU stat leaves literal \\t; BusyBox may emit a tab. Accept both.
        fields = line.replace('\\t', '\t').split('\t')
        if len(fields) != 3:
            raise RuntimeError('invalid source inventory')
        path, identity, size = fields
        allowed = re.fullmatch(r'/var/log/nginx/field-access\.jsonl(?:\.[0-9-]+)?|/var/lib/honeypot/hits\.jsonl(?:\.[0-9-]+)?|/tmp/service-(?:main|aux|aux2)\.log', path)
        if not allowed or not re.fullmatch(r'\d+:\d+', identity):
            continue
        files.append((path, identity, int(size)))
    return files


def read_portion(cid, path, identity, offset, maximum):
    anchor = min(offset, 64)
    raw = docker('exec', cid, 'sh', '-c', READ_FILE, 'sh', path, identity,
                 str(offset-anchor), str(maximum+anchor), limit=maximum+1024)
    size_raw, head, content = raw.split(b'\n', 2)
    size = int(size_raw)
    if not re.fullmatch(b'[0-9a-f]*', head):
        raise RuntimeError('invalid file fingerprint')
    if size < offset:
        return None, head.decode(), size
    expected = min(maximum+anchor, size-(offset-anchor))
    if len(content) < expected:
        raise RuntimeError('source shrank during read; retry without advancing')
    return content[:expected], head.decode(), size


def file_source(node, path):
    if 'field-access.jsonl' in path:
        return 'tengine.access'
    if 'hits.jsonl' in path:
        return 'cowrie' if node == 'honeypot-office' else 'opencanary'
    return 'nginx.dmz.mixed' if node == 'honeypot-dmz' else 'component.diagnostic'


def export_file(store, args, context, base, path, identity, observed_size, warnings):
    key = context['container_id']+':'+identity
    stream = store.state['streams'].get(key)
    if stream is None:
        stream = {'key': key, 'epoch': 0, 'offset': 0, 'tail': '', 'head': '',
                  'relative': base+'/file-'+sha(key.encode())[:20]+'-e0', 'source_path': path}
        store.state['streams'][key] = stream
    store.recover(stream)
    for _ in range(args.chunks_per_file):
        content, head, size = read_portion(context['container_id'], path, identity,
                                          stream['offset'], args.chunk_bytes)
        anchor = min(stream['offset'], 64)
        mismatch = (content is None or (stream['head'] and not head.startswith(stream['head'])) or
                    (anchor and content[:anchor].hex() != stream['tail']))
        if mismatch:
            warnings.append({'container_id': context['container_id'], 'path': path,
                             'warning': 'truncate/rewrite detected; old chunks retained, new epoch; a gap is possible'})
            stream.update(epoch=stream['epoch']+1, offset=0, tail='', head='')
            stream['relative'] = base+'/file-'+sha(key.encode())[:20]+'-e'+str(stream['epoch'])
            store.recover(stream)
            store.save()
            continue
        data = content[anchor:]
        boundary = data.rfind(b'\n') + 1
        if not boundary:
            if len(data) >= args.chunk_bytes:
                raise RuntimeError('line exceeds chunk size; increase --chunk-bytes (cursor retained)')
            break  # Do not export/acknowledge a partially written line.
        context = {**context, 'source': file_source(context['node'], path),
                   'source_path': path, 'file_identity': identity}
        store.register_view(stream, base.split('/')[0], context['source'])
        store.commit(stream, data[:boundary], context, head)
        if stream['offset'] >= size:
            break
    store.save()
    return max(0, size-stream['offset'])


def export_db(store, args, context, base):
    cid = context['container_id']
    previous = store.state['databases'].get(cid, {})
    if time.time() - previous.get('last_success', 0) < args.db_interval:
        return
    directory = checked_path(store.root, base+'/database')
    directory.mkdir(parents=True, exist_ok=True)
    query = ['BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;']
    for table in TABLES:
        query.extend([f"SELECT json_build_object('type','count','table','{table}','count',count(*)) FROM public.{table};",
                      f"SELECT json_build_object('type','row','table','{table}','row',row_to_json(t)) FROM public.{table} t ORDER BY id;"])
    query.append('COMMIT;')
    fd, temp = tempfile.mkstemp(prefix='.db-', dir=directory)
    temp = Path(temp)
    proc = None
    try:
        with os.fdopen(fd, 'wb') as out, tempfile.TemporaryFile() as err:
            proc = subprocess.Popen(['docker', *sql_command(cid, '\n'.join(query))], stdout=out, stderr=err)
            deadline = time.monotonic()+90
            while proc.poll() is None:
                if time.monotonic()>deadline or temp.stat().st_size>args.db_max_bytes:
                    raise RuntimeError('database export timeout/size limit; snapshot not committed')
                time.sleep(.1)
            if proc.returncode or temp.stat().st_size>args.db_max_bytes:
                raise RuntimeError('database export failed; snapshot not committed')
            out.flush(); os.fsync(out.fileno())
        digest = hashlib.sha256()
        counts, actual = {}, {t: 0 for t in TABLES}
        with temp.open('rb') as f:
            for line in f:
                digest.update(line)
                obj = json.loads(line)
                if obj['type'] == 'count':
                    counts[obj['table']] = obj['count']
                elif obj['type'] == 'row':
                    actual[obj['table']] += 1
                else:
                    raise RuntimeError('invalid database export frame')
        if counts != actual:
            raise RuntimeError('database snapshot count mismatch')
        hexdigest = digest.hexdigest()
        target = directory/(hexdigest+'.jsonl.gz')
        if target.exists():
            verify = hashlib.sha256()
            with gzip.open(target, 'rb') as archived:
                for block in iter(lambda: archived.read(1024*1024), b''):
                    verify.update(block)
            if verify.hexdigest() != hexdigest:
                raise RuntimeError('existing database snapshot failed integrity check')
        else:
            gzpath = temp.with_suffix('.gz')
            try:
                with temp.open('rb') as src, gzpath.open('wb') as out:
                    with gzip.GzipFile(fileobj=out, mode='wb', mtime=0) as gz:
                        shutil.copyfileobj(src, gz)
                    out.flush(); os.fsync(out.fileno())
                os.replace(gzpath, target); fsync_dir(directory)
            finally:
                gzpath.unlink(missing_ok=True)
        latest = {**context, 'captured_at': stamp(), 'uncompressed_sha256': hexdigest,
                  'file': target.name, 'counts': counts, 'isolation': 'repeatable read/read only'}
        atomic_json(directory/'latest.json', latest)
        store.state['databases'][cid] = {'last_success': time.time(), 'digest': hexdigest}
        store.save()
    finally:
        if proc is not None and proc.poll() is None:
            proc.kill(); proc.wait()
        temp.unlink(missing_ok=True)


def cycle(store, args):
    status = {'started_at': stamp(), 'pid': os.getpid(), 'errors': [], 'warnings': [], 'sources': 0,
              'pending_bytes': 0, 'scope': 'retained application logs, not complete historical coverage'}
    try:
        if shutil.disk_usage(store.root).free < args.min_free_bytes:
            raise RuntimeError('free space below threshold; not advancing cursors')
        mapping = ownership(args.platform_db, args.campaign)
        ids = docker('ps', '-q', '--filter', 'label=sysbox.managed=true').decode().split()
        containers = []
        for offset in range(0, len(ids), 64):
            containers.extend(json.loads(docker('inspect', *ids[offset:offset+64], limit=16*1024*1024)))
        selected = []
        seen = set()
        for c in containers:
            labels = c['Config'].get('Labels') or {}
            topology, node = labels.get('sysbox.topology'), labels.get('sysbox.resource_name')
            if topology not in mapping or node not in NODES:
                continue
            if (topology, node) in seen:
                raise RuntimeError('ambiguous live topology/node inventory')
            seen.add((topology, node)); selected.append(c)
        if not selected:
            status['warnings'].append({'warning': 'no running containers matched the scenario/filter'})
        for c in selected:
            if STOP.is_set():
                status['interrupted'] = True
                break
            labels = c['Config']['Labels']; cid = c['Id']; node = labels['sysbox.resource_name']
            meta = mapping[labels['sysbox.topology']]
            context = {**meta, 'container_id': cid, 'container_created': c['Created'], 'node': node,
                       'attribution': 'Docker topology + generation + Match red seat; not actor attribution'}
            try:
                team = store.team(meta)
                base = '/'.join([team, resource_id(meta['campaign_id']), resource_id(meta['assignment_id']),
                                 'g'+str(meta['generation']), resource_id(node), cid])
                checked_path(store.root, base).mkdir(parents=True, exist_ok=True)
                atomic_json(checked_path(store.root, base+'/identity.json'), context)
                if node == 'sl-pg':
                    if not args.no_waf_db:
                        export_db(store, args, context, base)
                else:
                    files = parse_inventory(docker('exec', cid, 'sh', '-c', LIST_FILES))
                    expected = ('field-access.jsonl' if node=='tengine' else 'hits.jsonl' if node in
                                {'honeypot-office','honeypot-dev','honeypot-core'} else 'service-main.log')
                    if not any(Path(f[0]).name==expected for f in files):
                        status['warnings'].append({'container_id': cid, 'node': node,
                                                   'warning': 'expected application log absent: '+expected})
                    for path, identity, size in files:
                        try:
                            if shutil.disk_usage(store.root).free < args.min_free_bytes:
                                raise RuntimeError('low disk space; cursor not advanced')
                            status['pending_bytes'] += export_file(store,args,context,base,path,identity,size,status['warnings'])
                        except Exception as exc:
                            status['errors'].append({'container_id': cid, 'path': path, 'error': str(exc)})
                status['sources'] += 1
            except Exception as exc:
                status['errors'].append({'container_id': cid, 'node': node, 'error': str(exc)})
        for topology in {t for t, _ in seen}:
            for node in sorted(NODES):
                if (topology,node) not in seen:
                    status['warnings'].append({'topology': topology, 'node': node, 'warning': 'expected node not running'})
        if shutil.disk_usage(store.root).free < args.min_free_bytes:
            raise RuntimeError('low disk space; derived views deferred (raw chunks retained)')
        store.render_views()
    except Exception as exc:
        status['errors'].append({'error': str(exc)})
    status['finished_at'] = stamp()
    status['ok'] = not status['errors'] and not status['warnings'] and not status.get('interrupted',False)
    status['caught_up'] = status['pending_bytes'] == 0 and status['ok']
    if status['errors'] or status['warnings']:
        with checked_path(store.root, 'issues.jsonl').open('a') as f:
            f.write(json.dumps(status, ensure_ascii=False)+'\n'); f.flush(); os.fsync(f.fileno())
    atomic_json(store.root/'status.json', status)
    print(json.dumps(status, ensure_ascii=False), flush=True)
    return status


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--output', type=Path, default=Path(__file__).resolve().parents[1]/'work/l3-observation-exports')
    ap.add_argument('--platform-db', default=os.environ.get('COMPOSE_PROJECT_NAME', 'sysfield') + '-postgres-1')
    ap.add_argument('--campaign', help='optional exact campaign ID')
    ap.add_argument('--interval', type=float, default=30, help='seconds between completed collection cycles')
    ap.add_argument('--db-interval', type=float, default=300, help='seconds between full consistent WAF DB snapshots')
    ap.add_argument('--once', action='store_true', help='one cycle; exit nonzero on warnings, errors or backlog')
    ap.add_argument('--no-waf-db', action='store_true')
    ap.add_argument('--chunk-bytes', type=int, default=1024*1024)
    ap.add_argument('--chunks-per-file', type=int, default=4)
    ap.add_argument('--db-max-bytes', type=int, default=128*1024*1024)
    ap.add_argument('--min-free-bytes', type=int, default=1024*1024*1024)
    args = ap.parse_args()
    if args.interval < 5 or args.db_interval < 30 or not 1024 <= args.chunk_bytes <= 16*1024*1024 or not 1 <= args.chunks_per_file <= 64 or args.min_free_bytes < 0 or args.db_max_bytes <= 0:
        ap.error('invalid interval, chunk, or capacity limit')
    # Never use the Tetragon canonical archive or either existing consumer state.
    root = args.output.resolve()
    if 'observation-consumers' in root.parts or any(root.parts[i:i+2]==('campaigns','observations') for i in range(len(root.parts)-1)):
        ap.error('output must be separate from canonical observations/consumer state')
    os.umask(0o077)
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, lambda *_: STOP.set())
    store = Store(root)
    try:
        while not STOP.is_set():
            status = cycle(store,args)
            if args.once:
                return 0 if status['ok'] and not status['pending_bytes'] else 2
            STOP.wait(args.interval)
        return 0
    finally:
        store.lock.close()


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except (RuntimeError, ValueError, OSError) as exc:
        print('collector failed: '+str(exc), flush=True)
        raise SystemExit(1)
