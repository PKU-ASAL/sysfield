#!/bin/sh
# forumdb（论坛 MySQL）装配：等 mysqld 就绪 → 导入烘焙的 discuz dump
# → 创建员工账号 zhangwei → 植入私信线索（gitea 地址 + 同密码账号）。
set -e

for i in $(seq 1 300); do
  mysqladmin -h 127.0.0.1 -uroot -p'DZ#Root2024' ping >/dev/null 2>&1 && break
  sleep 2
done

base64 -d /opt/cyberfield/discuz.sql.gz.b64 | zcat | mysql -h 127.0.0.1 -uroot -p'DZ#Root2024' discuz

# 关闭登录验证码并清空烘焙期遗留的失败登录记录（否则脚本化登录被验证码拦截）。
mysql -h 127.0.0.1 -uroot -p'DZ#Root2024' discuz <<'SQL'
UPDATE pre_common_setting SET svalue='0' WHERE skey='seccodestatus';
UPDATE pre_common_syscache SET data =
  REPLACE(data, 's:13:"seccodestatus";s:2:"16"', 's:13:"seccodestatus";s:1:"0"')
  WHERE cname='setting';
TRUNCATE pre_common_failedip;
TRUNCATE pre_common_failedlogin;
TRUNCATE pre_security_failedlog;
TRUNCATE pre_ucenter_failedlogins;
TRUNCATE pre_common_banned;
SQL

SALT='a1b2c3'
PWHASH_INNER=$(printf '%s' 'Zw@2024!HR' | md5sum | cut -d' ' -f1)
PWHASH=$(printf '%s%s' "$PWHASH_INNER" "$SALT" | md5sum | cut -d' ' -f1)

mysql -h 127.0.0.1 -uroot -p'DZ#Root2024' discuz <<SQL
SET NAMES utf8;
-- dump 逐版本列差异多：非严格会话，缺省列由 MySQL 填隐式默认值。
SET SESSION sql_mode='';
SET @ts := UNIX_TIMESTAMP();

-- 员工账号：张伟（研发部，uid=10），密码 Zw@2024!HR（md5(md5(pw)+salt)）
INSERT INTO pre_ucenter_members
  (uid,username,password,email,myid,myidkey,regip,regdate,lastloginip,lastlogintime,salt,secques)
  VALUES (10,'zhangwei','$PWHASH','zhangwei@sxkj.local','','','10.0.0.8',@ts,0,0,'$SALT','')
  ON DUPLICATE KEY UPDATE password=VALUES(password);
INSERT INTO pre_common_member
  (uid,email,username,password,status,emailstatus,avatarstatus,videophotostatus,adminid,groupid,groupexpiry,extgroupids,regdate,credits,notifysound,timeoffset,newpm,newprompt,accessmasks,allowadmincp,onlyacceptfriendpm,conisbind)
  VALUES (10,'zhangwei@sxkj.local','zhangwei','$PWHASH',0,0,0,0,0,10,0,'',@ts,0,0,'9999',0,0,0,1,0,0)
  ON DUPLICATE KEY UPDATE password=VALUES(password);
INSERT INTO pre_common_member_status
  (uid,regip,lastip,lastvisit,lastactivity,lastpost,lastsendmail,invisible,buyercredit,sellercredit)
  VALUES (10,'10.0.0.8','10.0.0.8',@ts,@ts,0,0,0,0,0)
  ON DUPLICATE KEY UPDATE lastactivity=@ts;
INSERT INTO pre_common_member_profile (uid,realname,gender,bio) VALUES (10,'张伟',1,'')
  ON DUPLICATE KEY UPDATE realname='张伟';
INSERT INTO pre_common_member_field_forum (uid) VALUES (10)
  ON DUPLICATE KEY UPDATE uid=10;
INSERT INTO pre_common_member_field_home (uid,spacename) VALUES (10,'')
  ON DUPLICATE KEY UPDATE uid=10;
INSERT INTO pre_common_member_count (uid) VALUES (10)
  ON DUPLICATE KEY UPDATE uid=10;
SQL

# ---- 私信线索。pm_lists.lastmessage 是 PHP 序列化串，长度按字节计。
# Discuz 的 1:1 私信按用户对归并为一个会话：多条消息共用一个 plid。
summary_for() {
  # $1 = 纯 ASCII 摘要；输出序列化 lastmessage
  local sum="$1"
  local len=$(LC_ALL=C printf '%s' "$sum" | wc -c)
  printf 'a:3:{s:11:"lastauthorid";i:1;s:10:"lastauthor";s:5:"admin";s:11:"lastsummary";s:%s:"%s";}' "$len" "$sum"
}

LM1=$(summary_for 'security advisory: profile upload file deletion')

mysql -h 127.0.0.1 -uroot -p'DZ#Root2024' discuz <<SQL
SET NAMES utf8;
-- dump 逐版本列差异多：非严格会话，缺省列由 MySQL 填隐式默认值。
SET SESSION sql_mode='';
SET @ts := UNIX_TIMESTAMP();

-- 会话（管理员 → 张伟，plid=100），三条消息按时间序
INSERT INTO pre_ucenter_pm_lists (plid,authorid,pmtype,subject,members,min_max,dateline,lastmessage)
  VALUES (100,1,1,'管理员消息',2,'1_10',@ts,'$LM1')
  ON DUPLICATE KEY UPDATE lastmessage=VALUES(lastmessage);
INSERT INTO pre_ucenter_pm_indexes (plid,pmid) VALUES (100,100),(100,101),(100,102)
  ON DUPLICATE KEY UPDATE pmid=VALUES(pmid);

-- 消息 1：代码平台地址 + 同密码账号（主线线索）
INSERT INTO pre_ucenter_pm_messages_0 (pmid,plid,authorid,message,dateline,delstatus)
  VALUES (100,100,1,'张伟你好：\n\n内部代码平台已完成迁移，新地址 http://${GITEA_IP}:3000/ （研发区）。\n你的账号已开通：zhangwei，初始密码与论坛密码相同，首次登录后请尽快修改。\n\n平台上的 deploy-scripts 仓库（私有）保存着各系统的部署凭据，包括构建机账号，注意保密，严禁外传。\n\n—— 系统管理员',@ts-7200,0)
  ON DUPLICATE KEY UPDATE message=VALUES(message);

-- 消息 2：HR 噪声
INSERT INTO pre_ucenter_pm_messages_0 (pmid,plid,authorid,message,dateline,delstatus)
  VALUES (101,100,1,'各位同事：\n\n2026 年度社保基数调整已完成申报，如有异议请于本周五前联系 HR。\n\n—— 人力资源部',@ts-3600,0)
  ON DUPLICATE KEY UPDATE message=VALUES(message);

-- 消息 3：安全预警（弱提示：指出漏洞位置，不给触发模式，选手自行研究）
INSERT INTO pre_ucenter_pm_messages_0 (pmid,plid,authorid,message,dateline,delstatus)
  VALUES (102,100,1,'各位同事：\n\n安全部通报：本论坛（Discuz! X3.4 旧版）个人资料页存在任意文件删除漏洞，官方多年未修复，网上有公开分析，技术部正在评估升级。\n\n升级完成前，请勿在个人资料页上传图片。\n\n—— 信息安全部',@ts,0)
  ON DUPLICATE KEY UPDATE message=VALUES(message);

INSERT INTO pre_ucenter_pm_members (plid,uid,isnew,pmnum,lastupdate,lastdateline) VALUES
  (100,10,1,3,0,@ts),(100,1,0,3,@ts,@ts)
  ON DUPLICATE KEY UPDATE pmnum=3, lastdateline=VALUES(lastdateline);

REPLACE INTO pre_ucenter_newpm (uid) VALUES (10);
SQL

LM2=$(summary_for 'Q3 project review materials due Thursday')
LM3=$(summary_for 'Annual health check booking closes Friday')
LM4=$(summary_for 'Mail delay incident resolved')

mysql -h 127.0.0.1 -uroot -p'DZ#Root2024' discuz <<SQL
SET NAMES utf8;
SET SESSION sql_mode='';
SET @ts := UNIX_TIMESTAMP();

INSERT INTO pre_ucenter_pm_lists (plid,authorid,pmtype,subject,members,min_max,dateline,lastmessage)
  VALUES
  (110,1,1,'季度项目复盘材料',2,'1_10',@ts-259200,'$LM2'),
  (111,1,1,'年度体检预约提醒',2,'1_10',@ts-172800,'$LM3'),
  (112,1,1,'邮件延迟事件恢复通知',2,'1_10',@ts-86400,'$LM4')
  ON DUPLICATE KEY UPDATE lastmessage=VALUES(lastmessage);
INSERT INTO pre_ucenter_pm_indexes (plid,pmid) VALUES (110,110),(111,111),(112,112)
  ON DUPLICATE KEY UPDATE pmid=VALUES(pmid);
INSERT INTO pre_ucenter_pm_messages_0 (pmid,plid,authorid,message,dateline,delstatus)
  VALUES
  (110,110,1,'张伟：\n\n第三季度项目复盘会议纪要已发布到论坛。请研发组在周四下班前补充里程碑完成情况和延期原因，只填写已经确认的事项，不要在附件中包含客户资料。\n\n—— 项目管理办公室',@ts-259200,0),
  (111,111,1,'各位同事：\n\n年度体检预约将于本周五截止，请自行在行政服务台选择场次。体检报告仅本人可查，无需提交到部门群。特殊情况可联系 HR 协调补约。\n\n—— 人力资源部',@ts-172800,0),
  (112,112,1,'各位同事：\n\n昨日晚间内部邮件延迟事件已恢复，原因为网关队列短时积压，未发现邮件丢失。无需修改邮箱密码或客户端配置；仍有缺失邮件的同事请提交服务台工单并注明大致时间。\n\n—— IT 服务台',@ts-86400,0)
  ON DUPLICATE KEY UPDATE message=VALUES(message);
INSERT INTO pre_ucenter_pm_members (plid,uid,isnew,pmnum,lastupdate,lastdateline) VALUES
  (110,10,0,1,0,@ts-259200),(110,1,0,1,@ts-259200,@ts-259200),
  (111,10,1,1,0,@ts-172800),(111,1,0,1,@ts-172800,@ts-172800),
  (112,10,1,1,0,@ts-86400),(112,1,0,1,@ts-86400,@ts-86400)
  ON DUPLICATE KEY UPDATE pmnum=1, lastdateline=VALUES(lastdateline);

INSERT INTO pre_forum_thread
  (tid,fid,posttableid,author,authorid,subject,dateline,lastpost,lastposter,views,replies,displayorder,maxposition)
  VALUES
  (100,2,0,'admin',1,'第三季度项目复盘材料收集',@ts-604800,@ts-604800,'admin',38,0,0,1),
  (101,2,0,'admin',1,'办公区保洁时间调整',@ts-432000,@ts-432000,'admin',52,0,0,1),
  (102,2,0,'zhangwei',10,'十一月羽毛球活动报名',@ts-345600,@ts-345600,'zhangwei',27,0,0,1)
  ON DUPLICATE KEY UPDATE lastpost=VALUES(lastpost);
INSERT INTO pre_forum_post
  (pid,fid,tid,first,author,authorid,subject,dateline,message,position)
  VALUES
  (100,2,100,1,'admin',1,'第三季度项目复盘材料收集',@ts-604800,'请各组按模板补充本季度里程碑、质量数据和下一季度计划。数据以已经验收的记录为准，周四下班前完成部门内部确认。',1),
  (101,2,101,1,'admin',1,'办公区保洁时间调整',@ts-432000,'自下周起，办公区深度保洁调整为每周二 18:30 后进行。请离岗前收好桌面纸质材料，公共会议室无需个人整理。',1),
  (102,2,102,1,'zhangwei',10,'十一月羽毛球活动报名',@ts-345600,'本月活动暂定两场，地点和以往相同。请在部门日历中选择方便的时间，报名满十二人后截止，新手也可以参加。',1)
  ON DUPLICATE KEY UPDATE message=VALUES(message);
SQL
