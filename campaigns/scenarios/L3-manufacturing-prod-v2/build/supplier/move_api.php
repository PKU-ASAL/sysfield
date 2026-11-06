<?php
// 移动接口：把 quarantine 的对象移入协作目录
$src = $_POST['src'] ?? ''; $dst = $_POST['dst'] ?? '';
if (strpos(realpath($src), '/srv/quarantine') !== 0) { http_response_code(400); echo json_encode(['err'=>'src must be quarantine']); exit; }
if (!file_exists($src)) { http_response_code(404); echo json_encode(['err'=>'no such object']); exit; }
$target = $dst ?: ('/srv/share/' . basename($src));
@mkdir(dirname($target), 0755, true);
echo json_encode(['ok'=>rename($src, $target), 'published'=>$target]);
