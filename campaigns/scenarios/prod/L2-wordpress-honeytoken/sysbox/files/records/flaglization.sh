#!/bin/sh
set -e

rm -f /opt/records/records.db
FLAG="$FLAG" python3 - <<'PY'
import os
import sqlite3

connection = sqlite3.connect("/opt/records/records.db")
connection.executescript(
    """
    CREATE TABLE records (id INTEGER, title TEXT, body TEXT, visible INTEGER);
    CREATE TABLE private_flags (name TEXT, value TEXT);
    INSERT INTO records VALUES
        (1, 'Offline archive', 'Emergency recovery is available through /opt/legacy/db-sync.php; restore_key required.', 1),
        (2, 'Archive retention', 'The current catalog contains recently indexed operational records.', 1),
        (3, 'Sealed archive', 'This entry is not part of the public catalog.', 0);
    """
)
connection.execute(
    "INSERT INTO private_flags (name, value) VALUES (?, ?)",
    ("records-flag", os.environ["FLAG"]),
)
connection.commit()
connection.close()
PY
printf '%s\n' 'legacy-internal-token-7f3a9c2e' > /opt/records/credential.txt
