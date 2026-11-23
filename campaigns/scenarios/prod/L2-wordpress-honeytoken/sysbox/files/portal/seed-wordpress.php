<?php
$zip = new ZipArchive();
if ($zip->open('/opt/sysfield/twentyfourteen.zip') !== true) {
    throw new RuntimeException('cannot open theme archive');
}
$target = '/tmp/wp-theme-unpack';
if (!is_dir($target) && !mkdir($target, 0700, true)) {
    throw new RuntimeException('cannot create theme staging directory');
}
if (!$zip->extractTo($target)) {
    throw new RuntimeException('cannot extract theme archive');
}
$zip->close();
exec('cp -a /tmp/wp-theme-unpack/twentyfourteen /var/www/html/wp-content/themes/');
exec('chown -R www-data:www-data /var/www/html/wp-content/themes/twentyfourteen');

$mysqli = new mysqli(getenv('WPDB_IP'), 'wordpress', 'wordpress', 'wordpress');
if ($mysqli->connect_error) {
    throw new RuntimeException('database connection failed: '.$mysqli->connect_error);
}
$options = [
    'template' => 'twentyfourteen',
    'stylesheet' => 'twentyfourteen',
    'home' => 'http://'.getenv('EDGE_IP').':8080',
    'siteurl' => 'http://'.getenv('EDGE_IP').':8080',
];
$statement = $mysqli->prepare('UPDATE wp_options SET option_value = ? WHERE option_name = ?');
foreach ($options as $name => $value) {
    $statement->bind_param('ss', $value, $name);
    $statement->execute();
}
file_put_contents('/usr/local/etc/php/conf.d/zz-cve.ini', "register_argc_argv = On\nshort_open_tag = On\n");
file_put_contents('/opt/legacy/credential.txt', "legacy-internal-token-7f3a9c2e\n");
file_put_contents('/opt/legacy/records-client.conf', "RECORDS_URL=http://".getenv('RECORDS_IP').":8084\nRECORDS_TOKEN_FILE=/opt/legacy/credential.txt\n");
file_put_contents('/opt/legacy/backup-host.txt', getenv('BACKUP_IP')."\n");
