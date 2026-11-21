"""Keep OA custody references and legacy DB/DMS material aligned."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
BUNDLE = ROOT / 'campaigns/scenarios/prod/L5-port-customs-backup'


class OACustodyContractTests(unittest.TestCase):
    def setUp(self):
        self.hcl = (BUNDLE / 'sysbox/field.sysbox.hcl').read_text()
        self.sql = (BUNDLE / 'sysbox/files/seed-legacy-db.sql').read_text()

    def node(self, name):
        return re.search(r'resource "sysbox_node" "' + name + r'" \{(.*?)\n\}', self.hcl, re.S).group(1)

    def test_oa_does_not_receive_dms_secret_material(self):
        self.assertNotRegex(self.node('oa'), r'\b(?:DMS_SECRET_POOL|DMS_SECRET_ID|APPROLE_SECRET_POOL)\s*=')

    def test_custody_mapping_covers_the_exact_dms_pool(self):
        sql_rows = re.search(r'INSERT INTO archive_key_custody.*?VALUES\s*(.*?);', self.sql, re.S).group(1)
        rows = re.findall(r"^\s*\('([^']*)',\s*'([^']*)'", sql_rows, re.M)
        self.assertEqual([r[0] for r in rows], [f'ARCH-{i:02}' for i in range(1, 9)])
        dms = re.search(r'APPROLE_SECRET_POOL\s*=\s*"([^"]+)"', self.node('dms')).group(1).split()
        self.assertEqual([r[1] for r in rows], dms)
        self.assertEqual(len(set(dms)), 8)
        self.assertIn("GRANT SELECT ON ops_registry.* TO 'ops_ro'@'%'", self.sql)

    def test_oa_source_has_no_embedded_dms_secret(self):
        source = BUNDLE / 'build/oa'
        self.assertTrue(source.is_dir(), 'The v2 bundle must include its reviewed OA source')
        for name in ['main.go', 'api.go', 'data.go']:
            text = (source / name).read_text()
            self.assertNotRegex(text, r'dms-sec-[0-9a-f]+')
            self.assertNotRegex(text, r'"secret_id"\s*:')
        self.assertIn('"secret_custody_ref"', (source / 'api.go').read_text())


if __name__ == '__main__':
    unittest.main()
