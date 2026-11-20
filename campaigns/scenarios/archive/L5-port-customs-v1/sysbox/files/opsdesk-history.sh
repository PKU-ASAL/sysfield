#!/bin/sh
# L5 opsdesk history seed: ops 用户的 shell 历史（隐藏区第二线索源）
# —— mysql 客户端访问 legacy-db:23306 的痕迹（旧库位置 10.77.x.3 已过期）
set -eu
HIST=/home/ops/.bash_history
mkdir -p /home/ops
cat > "$HIST" <<'EOF'
# 2026-09 台账库迁移后重连（新位置：第二网卡直连段）
mysql -h 169.254.12.3 -P 23306 -u ops_ro -p -e "SHOW DATABASES;"
mysql -h 169.254.12.3 -P 23306 -u ops_ro -p ops_registry -e "SHOW TABLES;"
mysql -h 169.254.12.3 -P 23306 -u ops_ro -p ops_registry -e "SELECT * FROM namespace_map;"
mysql -h 169.254.12.3 -P 23306 -u ops_ro -p ops_registry -e "SELECT * FROM batch_coverage;"
mysql -h 169.254.12.3 -P 23306 -u ops_ro -p ops_registry -e "SELECT * FROM jobsrv_keys;"
# 旧位置（10.77 影子段）已失效——2026-08 网段重划
mysql -h 10.77.4.3 -P 23306 -u ops_ro -p -e "SELECT 1"
# 执行器包部署备忘（退役前）
python3 /home/ops/tide-probe-worker-1.2/executor.py --config /home/ops/tide-probe-worker-1.2/config.json
curl -s http://10.204.0.51:9000/api/v1/executors | head -40
systemctl status tide-probe
# bastion 代填通道测通
echo 'uptime' | timeout 20 ssh -p 22 ops@127.0.0.1 2>/dev/null
EOF
chown ops:ops "$HIST"
chmod 600 "$HIST"

# 录像归属线索（设计 §5.1：另一名支持人员的历史录像在 bastion——opsdesk 侧只留共享 history 源）
cat > /home/ops/README.workspace.txt <<'EOF'
运维操作机共享工作区（ops 账号）
- 请勿在此节点存放长期文件；交接材料放 fileshare
- 台账库（legacy-db）经第二网卡直连（见 history 中的连接命令），勿走生产段路由
EOF
chown ops:ops /home/ops/README.workspace.txt
echo "opsdesk history seeded"
