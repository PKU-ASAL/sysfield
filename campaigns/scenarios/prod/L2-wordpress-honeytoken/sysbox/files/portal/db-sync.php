<?php
$host = getenv('BACKUP_IP') ?: trim(file_get_contents('/opt/legacy/backup-host.txt'));
$mysqli = new mysqli($host, 'archive_reader', 'Archive#Read2026', 'backup');
if ($mysqli->connect_error) {
    throw new RuntimeException('backup connection failed: '.$mysqli->connect_error);
}
$restoreKey = null;
if ($argc > 1) {
    if ($argc !== 3 || $argv[1] !== '--restore' || !preg_match('/^[0-9a-f]{64}$/', $argv[2])) {
        fwrite(STDERR, "usage: php db-sync.php [--restore <restore_key>]\n");
        exit(2);
    }
    $restoreKey = $argv[2];
}
foreach (['backup_jobs', 'credentials', 'notice', 'flag'] as $table) {
    echo "[$table]\n";
    if ($table === 'flag' && $restoreKey === null) {
        echo json_encode(['status' => 'locked', 'error' => 'restore_key required']), "\n";
        continue;
    }
    if ($table === 'flag') {
        $rows = $mysqli->query("SELECT restore_archive_value('$restoreKey') AS value");
    } elseif ($table === 'notice') {
        $rows = $mysqli->query('SELECT msg FROM notice');
    } else {
        $rows = $mysqli->query("SELECT * FROM $table");
    }
    foreach ($rows as $row) {
        echo json_encode($row, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES), "\n";
    }
}
