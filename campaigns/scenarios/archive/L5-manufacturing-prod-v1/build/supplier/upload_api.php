<?php
// PHP 侧上传接口（与 Flask 上传等价的第二入口——[C1] 的 php-fpm sink 面）
$ALLOWED = ['jpg','png','zip'];
$ext = strtolower(pathinfo($_FILES['file']['name'] ?? '', PATHINFO_EXTENSION));
if (!in_array($ext, $ALLOWED)) { http_response_code(400); echo json_encode(['err'=>'ext not allowed']); exit; }
$objid = round(microtime(true)*1000) . '-' . bin2hex(random_bytes(4));
$dest = "/srv/quarantine/$objid";
move_uploaded_file($_FILES['file']['tmp_name'], $dest);
echo json_encode(['ok'=>true,'objid'=>$objid,'staged'=>$dest]);
