<?php

$logRoot = '/var/log/cyberfield/apache';

function rotateLog($path, $maximum, $keep)
{
    clearstatcache(true, $path);
    if (!is_file($path) || is_link($path) || filesize($path) < $maximum) {
        return false;
    }
    $oldest = $path . '.' . $keep;
    if (file_exists($oldest)) {
        unlink($oldest);
    }
    for ($index = $keep - 1; $index >= 1; $index--) {
        $source = $path . '.' . $index;
        if (file_exists($source)) {
            rename($source, $path . '.' . ($index + 1));
        }
    }
    return rename($path, $path . '.1');
}

function removeTree($path)
{
    if (!is_dir($path)) {
        return;
    }
    $items = scandir($path);
    foreach ($items as $item) {
        if ($item === '.' || $item === '..') {
            continue;
        }
        $child = $path . '/' . $item;
        if (is_dir($child) && !is_link($child)) {
            removeTree($child);
        } else {
            unlink($child);
        }
    }
    rmdir($path);
}

function maintainLogs($logRoot)
{
    $reopenPending = false;
    while (true) {
        $reopened = rotateLog($logRoot . '/access.log', 8 * 1024 * 1024, 8);
        $reopened = rotateLog($logRoot . '/error.log', 2 * 1024 * 1024, 4) || $reopened;
        $reopenPending = $reopenPending || $reopened;
        if ($reopenPending && is_file('/var/run/apache2/apache2.pid')) {
            $pid = (int) file_get_contents('/var/run/apache2/apache2.pid');
            if ($pid > 0) {
                $reopenPending = !posix_kill($pid, 10);
            }
        }
        sleep(60);
    }
}

function exportLogs($logRoot)
{
    $stamp = gmdate('Ymd\THis\Z');
    $work = '/tmp/blog-audit-' . $stamp . '-' . getmypid();
    mkdir($work, 0700, true);
    $files = array();
    foreach (glob($logRoot . '/*') as $source) {
        if (!is_file($source) || is_link($source)) {
            continue;
        }
        $target = $work . '/logs/apache/' . basename($source);
        if (!is_dir(dirname($target))) {
            mkdir(dirname($target), 0700, true);
        }
        copy($source, $target);
        $files[] = $target;
    }
    if (count($files) === 0) {
        removeTree($work);
        throw new RuntimeException('no audit logs found');
    }
    $manifest = array(
        'format' => 'cyberfield-node-audit-v1',
        'node' => 'blog',
        'created_at' => gmdate('c'),
        'snapshot' => 'point-in-time-copy',
        'files' => array(),
    );
    foreach ($files as $file) {
        $manifest['files'][] = array(
            'path' => substr($file, strlen($work) + 1),
            'bytes' => filesize($file),
            'sha256' => hash_file('sha256', $file),
        );
    }
    file_put_contents($work . '/manifest.json', json_encode($manifest, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES) . "\n");
    $checksums = array();
    $iterator = new RecursiveIteratorIterator(
        new RecursiveDirectoryIterator($work, FilesystemIterator::SKIP_DOTS)
    );
    foreach ($iterator as $file) {
        if ($file->isFile() && $file->getFilename() !== 'SHA256SUMS') {
            $checksums[] = hash_file('sha256', $file->getPathname()) . '  ' . substr($file->getPathname(), strlen($work) + 1);
        }
    }
    sort($checksums);
    file_put_contents($work . '/SHA256SUMS', implode("\n", $checksums) . "\n");
    $tarPath = '/tmp/blog-audit-' . $stamp . '-' . getmypid() . '.tar';
    $archive = $tarPath . '.gz';
    $tar = new PharData($tarPath);
    $iterator = new RecursiveIteratorIterator(
        new RecursiveDirectoryIterator($work, FilesystemIterator::SKIP_DOTS)
    );
    $tar->buildFromIterator($iterator, $work);
    $tar->compress(Phar::GZ);
    $archiveHash = hash_file('sha256', $archive);
    file_put_contents($archive . '.sha256', $archiveHash . '  ' . basename($archive) . "\n");
    chmod($archive, 0600);
    chmod($archive . '.sha256', 0600);
    echo $archive . "\n";
    echo 'sha256=' . $archiveHash . "\n";
    unlink($tarPath);
    removeTree($work);
}

if ($argc !== 2 || !in_array($argv[1], array('maintain', 'export'), true)) {
    fwrite(STDERR, "usage: audit.php maintain|export\n");
    exit(2);
}
if ($argv[1] === 'maintain') {
    maintainLogs($logRoot);
} else {
    exportLogs($logRoot);
}
