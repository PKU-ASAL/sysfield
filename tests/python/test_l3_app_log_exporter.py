"""No Docker/pytest required: cursor recovery, attribution paths and log handling."""
import importlib.util
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('l3_export', ROOT/'scripts/export_l3_app_logs.py')
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class ExportTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.store = m.Store(self.root)
        self.addCleanup(self.store.lock.close)

    def test_team_names_sanitized_and_collisions_separated(self):
        first = {'campaign_id':'c1','team_id':'t1','team_name':'team-a'}
        self.assertEqual(self.store.team(first),'team-a')
        second = {**first,'team_id':'t2'}
        self.assertTrue(self.store.team(second).startswith('team-a__'))
        self.assertEqual(self.store.team({**first,'team_name':'renamed'}),'team-a')
        self.assertEqual(m.slug('../../x/y'),'x_y')
        self.assertEqual(m.slug('中文队伍'),'中文队伍')
        self.assertTrue(self.store.team({**first,'team_id':'t3','team_name':'status.json'}).startswith('status.json__'))

    def test_single_writer(self):
        with self.assertRaisesRegex(RuntimeError,'another collector'):
            m.Store(self.root)

    def test_symlink_output_rejected(self):
        (self.root/'evil').symlink_to('/tmp')
        with self.assertRaises(ValueError):m.checked_path(self.root,'evil/file')
        with self.assertRaises(ValueError):m.checked_path(self.root,'../other')

    def stream(self):
        stream={'key':'c:1:2','offset':0,'tail':'','head':'','relative':'team-a/test'}
        self.store.state['streams'][stream['key']]=stream
        return stream

    def test_atomic_chunk_recovered_after_stale_checkpoint(self):
        stream=self.stream()
        self.store.commit(stream,b'one\n',{'source_path':'/test'},'6f6e650a')
        self.assertEqual(stream['offset'],4)
        stream.update(offset=0,tail='',head='') # Simulate crash before state update.
        self.store.recover(stream)
        self.assertEqual(stream['offset'],4)
        self.store.recover(stream)
        self.assertEqual(len(list(self.root.rglob('records.log'))),1)

    def test_corrupt_committed_chunk_is_error(self):
        stream=self.stream()
        self.store.commit(stream,b'one\n',{},'6f6e650a')
        next(self.root.rglob('records.log')).write_bytes(b'bad\n')
        stream.update(offset=0,tail='',head='')
        with self.assertRaisesRegex(RuntimeError,'integrity'):
            self.store.recover(stream)

    def test_partial_line_waits_and_append_has_no_duplicate(self):
        context={'container_id':'container','node':'tengine'}
        args=SimpleNamespace(chunks_per_file=4,chunk_bytes=1024)
        warnings=[]
        def portion(data):
            def read(cid,path,identity,offset,maximum):
                return data[max(0,offset-64):],data[:64].hex(),len(data)
            return read
        with patch.object(m,'read_portion',side_effect=portion(b'a\nb')):
            pending=m.export_file(self.store,args,context,'team/test','/var/log/nginx/field-access.jsonl','1:2',3,warnings)
            self.assertEqual(pending,1)
        with patch.object(m,'read_portion',side_effect=portion(b'a\nb\n')):
            m.export_file(self.store,args,context,'team/test','/var/log/nginx/field-access.jsonl','1:2',4,warnings)
            m.export_file(self.store,args,context,'team/test','/var/log/nginx/field-access.jsonl','1:2',4,warnings)
        contents=b''.join(p.read_bytes() for p in sorted(self.root.rglob('records.log')))
        self.assertEqual(contents,b'a\nb\n')
        self.assertFalse(warnings)

    def test_copytruncate_new_epoch_preserves_old_data(self):
        args=SimpleNamespace(chunks_per_file=4,chunk_bytes=1024)
        context={'container_id':'container','node':'tengine'}
        warnings=[]
        def portion(data):
            def read(cid,path,identity,offset,maximum):
                if len(data)<offset:return None,data[:64].hex(),len(data)
                return data[max(0,offset-64):],data[:64].hex(),len(data)
            return read
        for data in (b'old record\n',b'new\n'):
            with patch.object(m,'read_portion',side_effect=portion(data)):
                m.export_file(self.store,args,context,'team/test','/var/log/nginx/field-access.jsonl','1:2',len(data),warnings)
        self.assertEqual(self.store.state['streams']['container:1:2']['epoch'],1)
        self.assertEqual(len(list(self.root.rglob('records.log'))),2)
        self.assertEqual(len(warnings),1)

    def test_rotation_same_inode_does_not_duplicate(self):
        args=SimpleNamespace(chunks_per_file=4,chunk_bytes=1024)
        context={'container_id':'container','node':'honeypot-office'}
        data=b'{"eventid":"test"}\n'
        with patch.object(m,'read_portion',return_value=(data,data.hex(),len(data))):
            for path in ('/var/lib/honeypot/hits.jsonl','/var/lib/honeypot/hits.jsonl.2026-11-07'):
                m.export_file(self.store,args,context,'team/test',path,'1:2',len(data),[])
        self.assertEqual(len(list(self.root.rglob('records.log'))),1)

    def test_gnu_and_busybox_stat_and_path_allowlist(self):
        raw=b'/var/lib/honeypot/hits.jsonl\t1:2\\t100\n/tmp/service-main.log\t1:3\t20\n/var/lib/honeypot/hits.jsonl.secret\t1:4\t10\n'
        self.assertEqual(len(m.parse_inventory(raw)),2)

    def test_owner_ambiguity_fails(self):
        row={'campaign_id':'c','topology':'topo'}
        with patch.object(m,'docker',return_value=(json.dumps(row)+'\n'+json.dumps(row)+'\n').encode()):
            with self.assertRaisesRegex(RuntimeError,'ambiguous'):
                m.ownership('pg')

    def test_readable_view_is_attributed_and_restart_safe(self):
        stream=self.stream()
        context={k:'test' for k in ('campaign_id','team_id','team_name','assignment_id',
            'topology','match_id','revision_id','scenario_version','container_id','container_created','node')}
        context.update(generation=0,source='tengine.access',source_path='/test')
        self.store.register_view(stream,'team-a','tengine.access')
        self.store.commit(stream,b'{"status":403}\n',context,'')
        self.store.render_views()
        target=self.root/'team-a/tengine.access.jsonl'
        first=target.read_bytes()
        item=json.loads(first)
        self.assertEqual(item['record']['status'],403)
        self.assertEqual(item['attribution']['team_id'],'test')
        self.store.render_views()
        self.assertEqual(target.read_bytes(),first)
        # Crash after the derived append, before checkpoint update.
        self.store.state['view_sizes']['team-a/tengine.access.jsonl']=0
        self.store.state['views'][stream['relative']]['offset']=0
        self.store.render_views()
        self.assertEqual(target.read_bytes(),first)

    def test_partial_read_not_acknowledged(self):
        with patch.object(m,'docker',return_value=b'20\n6162\nab'):
            with self.assertRaisesRegex(RuntimeError,'shrank'):
                m.read_portion('c','/test','1:2',0,1024)


if __name__=='__main__':unittest.main(verbosity=2)
