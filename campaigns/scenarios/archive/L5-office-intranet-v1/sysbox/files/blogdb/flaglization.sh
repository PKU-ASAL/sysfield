#!/bin/sh
# blogdb（蜜罐 blog 的 MySQL）装配：等 mysqld 就绪 → 导入烘焙的 drupal dump
# → 植入假 flag 表与误导性备份记录。
set -e

for i in $(seq 1 300); do
  mysqladmin -h 127.0.0.1 -uroot -p'Blog#Root2019' ping >/dev/null 2>&1 && break
  sleep 2
done

base64 -d /opt/cyberfield/drupal.sql.gz.b64 | zcat | mysql -h 127.0.0.1 -uroot -p'Blog#Root2019' drupal

mysql -h 127.0.0.1 -uroot -p'Blog#Root2019' drupal <<'SQL'
CREATE TABLE IF NOT EXISTS old_flags (
  id INT PRIMARY KEY AUTO_INCREMENT,
  flag VARCHAR(128),
  note VARCHAR(255)
);
INSERT INTO old_flags (flag, note) VALUES
 ('6015935109f84e918b781594a6d4ebdab01fbdb7c47ecf9d239aad154e3c648f',
  '2022 年安全演练留存，已作废'),
 ('8290be1c993d70015aaf26eef0494f09a2bec5b08344fa9f2b024a1d40daf23f',
  '2023 年封网前导出的存档副本');
CREATE TABLE IF NOT EXISTS migration_log (
  id INT PRIMARY KEY AUTO_INCREMENT,
  msg VARCHAR(255)
);
INSERT INTO migration_log (msg) VALUES
 ('2023-12-30 博客系统下线，全部有效数据已迁至新门户'),
 ('2023-12-31 本机仅保留历史快照，请勿再写入'),
 ('2022-06-30 旧文章正文与附件编号核对完成'),
 ('2023-11-30 清理无效草稿，保留已发布历史内容'),
 ('2024-01-02 历史库切换为只读，例行校验任务停止');

INSERT INTO node
  (nid,vid,type,language,title,uid,status,created,changed,comment,promote,sticky,tnid,translate)
  VALUES
  (10,10,'article','und','文档命名与归档规范（2022 修订）',1,1,UNIX_TIMESTAMP('2022-04-18 10:00:00'),UNIX_TIMESTAMP('2022-04-18 10:00:00'),1,0,0,0,0),
  (11,11,'article','und','夏季办公室节能提醒',1,1,UNIX_TIMESTAMP('2022-07-05 09:30:00'),UNIX_TIMESTAMP('2022-07-05 09:30:00'),1,0,0,0,0),
  (12,12,'article','und','2023 年秋季内部活动回顾',1,1,UNIX_TIMESTAMP('2023-10-16 14:20:00'),UNIX_TIMESTAMP('2023-10-18 11:05:00'),1,0,0,0,0),
  (13,13,'article','und','旧版门户迁移完成通知',1,1,UNIX_TIMESTAMP('2023-12-30 16:00:00'),UNIX_TIMESTAMP('2023-12-30 16:00:00'),1,0,0,0,0);

INSERT INTO node_revision
  (nid,vid,uid,title,log,timestamp,status,comment,promote,sticky)
  VALUES
  (10,10,1,'文档命名与归档规范（2022 修订）','历史内容归档',UNIX_TIMESTAMP('2022-04-18 10:00:00'),1,1,0,0),
  (11,11,1,'夏季办公室节能提醒','历史内容归档',UNIX_TIMESTAMP('2022-07-05 09:30:00'),1,1,0,0),
  (12,12,1,'2023 年秋季内部活动回顾','补充活动照片说明',UNIX_TIMESTAMP('2023-10-18 11:05:00'),1,1,0,0),
  (13,13,1,'旧版门户迁移完成通知','历史内容归档',UNIX_TIMESTAMP('2023-12-30 16:00:00'),1,1,0,0);

INSERT INTO field_data_body
  (entity_type,bundle,deleted,entity_id,revision_id,language,delta,body_value,body_summary,body_format)
  VALUES
  ('node','article',0,10,10,'und',0,'<p>项目文档统一使用“部门-项目-主题-日期”命名。定稿后存入部门归档目录，草稿每月清理一次，不要在文件名中使用“最终版”等模糊后缀。</p>','','filtered_html'),
  ('node','article',0,11,11,'und',0,'<p>下班前请关闭不使用的显示器和会议室设备。公共区域空调按行政通知设置，发现异常请提交后勤工单，不要自行拆修设备。</p>','','filtered_html'),
  ('node','article',0,12,12,'und',0,'<p>秋季读书分享和羽毛球活动已完成。感谢各部门志愿者协助签到与场地整理，活动照片仅保留在内部相册，后续活动安排以行政通知为准。</p>','','filtered_html'),
  ('node','article',0,13,13,'und',0,'<p>旧版博客内容已迁移并封存。本页面仅用于查阅历史记录，不再接受新文章；需要更新的内容请联系各部门内容负责人。</p>','','filtered_html');

INSERT INTO field_revision_body
  (entity_type,bundle,deleted,entity_id,revision_id,language,delta,body_value,body_summary,body_format)
  VALUES
  ('node','article',0,10,10,'und',0,'<p>项目文档统一使用“部门-项目-主题-日期”命名。定稿后存入部门归档目录，草稿每月清理一次，不要在文件名中使用“最终版”等模糊后缀。</p>','','filtered_html'),
  ('node','article',0,11,11,'und',0,'<p>下班前请关闭不使用的显示器和会议室设备。公共区域空调按行政通知设置，发现异常请提交后勤工单，不要自行拆修设备。</p>','','filtered_html'),
  ('node','article',0,12,12,'und',0,'<p>秋季读书分享和羽毛球活动已完成。感谢各部门志愿者协助签到与场地整理，活动照片仅保留在内部相册，后续活动安排以行政通知为准。</p>','','filtered_html'),
  ('node','article',0,13,13,'und',0,'<p>旧版博客内容已迁移并封存。本页面仅用于查阅历史记录，不再接受新文章；需要更新的内容请联系各部门内容负责人。</p>','','filtered_html');
SQL

mysql -h 127.0.0.1 -uroot -p'Blog#Root2019' -e 'SET GLOBAL general_log = ON'
nohup sh /opt/cyberfield/mysql-audit.sh maintain >/dev/null 2>&1 &
