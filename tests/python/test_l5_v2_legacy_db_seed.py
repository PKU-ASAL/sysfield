"""Regression checks for the L5 legacy database bootstrap contract."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
FILES = ROOT / "campaigns/scenarios/archive/L5-port-customs-v2/sysbox/files"


class LegacyDatabaseSeedTests(unittest.TestCase):
    def test_every_insert_target_is_created_first(self):
        sql = (FILES / "seed-legacy-db.sql").read_text(encoding="utf-8")
        definitions = {
            match.group(1).lower(): match.start()
            for match in re.finditer(
                r"^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][\w]*)",
                sql,
                re.IGNORECASE | re.MULTILINE,
            )
        }
        inserts = list(re.finditer(r"^\s*INSERT\s+INTO\s+([a-zA-Z_][\w]*)", sql, re.IGNORECASE | re.MULTILINE))
        self.assertTrue(inserts)
        for match in inserts:
            table = match.group(1).lower()
            with self.subTest(table=table):
                self.assertIn(table, definitions, f"INSERT target {table} has no CREATE TABLE")
                self.assertLess(definitions[table], match.start())

    def test_seed_import_does_not_discard_sql_errors(self):
        script = (FILES / "db-wait-seed.sh").read_text(encoding="utf-8")
        imports = [line for line in script.splitlines() if '< "$SEED"' in line]
        self.assertEqual(len(imports), 1)
        self.assertNotRegex(imports[0], r"2\s*>\s*/dev/null")


if __name__ == "__main__":
    unittest.main()
