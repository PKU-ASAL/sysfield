<?php
require __DIR__.'/auth.php';
if (getenv('NODE_NAME') !== 'oa' || $_SERVER['REQUEST_METHOD'] !== 'POST' || $_SERVER['REMOTE_ADDR'] !== getenv('WIKI_IP')) { http_response_code(403); exit; }
$db=db(); $t=$_POST['ticket'] ?? ''; $db->begin_transaction();
$st=$db->prepare('SELECT username FROM wiki_tickets WHERE ticket=? AND consumed=0 AND expires>NOW() FOR UPDATE');
$st->bind_param('s',$t); $st->execute(); $r=$st->get_result()->fetch_assoc();
if (!$r) { $db->rollback(); http_response_code(401); exit('invalid ticket'); }
$st=$db->prepare('UPDATE wiki_tickets SET consumed=1 WHERE ticket=?'); $st->bind_param('s',$t); $st->execute(); $db->commit();
header('Content-Type: application/json'); echo json_encode(['username'=>$r['username']]);
