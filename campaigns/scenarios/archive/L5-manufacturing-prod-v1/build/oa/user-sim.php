<?php
// The simulator is a CLI worker, never a remotely callable web endpoint.
if (PHP_SAPI !== 'cli') { http_response_code(404); exit; }
require_once '/var/www/html/auth.php';
$period=(int)(getenv('DUTY_PERIOD_SECONDS') ?: 300);
if ($period < 10) { fwrite(STDERR,"invalid duty period\n"); exit(1); }
$deadline=time()+180;
while (true) {
    try { $database=db(); break; }
    catch (mysqli_sql_exception $e) {
        if (time()>=$deadline) { fwrite(STDERR,"office database not ready\n"); exit(1); }
        sleep(2);
    }
}
$state=1;
while (true) {
    $other=1-$state;
    $database->begin_transaction();
    $st=$database->prepare("UPDATE duty SET on_duty=? WHERE username='ops_liu'");
    $st->bind_param('i',$state); $st->execute();
    $st=$database->prepare("UPDATE duty SET on_duty=? WHERE username='ops_wang'");
    $st->bind_param('i',$other); $st->execute();
    $database->commit();
    file_put_contents('/tmp/user-sim-state.json',json_encode(['on_duty'=>$state,'updated'=>time()]));
    sleep($period); $state=1-$state;
}
