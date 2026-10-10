# 共享参与者协调

后台协调与 access/reset 的 scope 来自定稿 Match 的全部席位。任一参与队伍重叠的请求
互斥，无关对局可并行；缺少定稿 Match 时拒绝执行，不从旧 team_id 推断参与者。
调度器把重叠请求留在 dispatcher 队列，避免等待锁的任务占满 worker。

切题涉及旧、新环境，首版采用 campaign 排他范围，一次持有并使用 inner revoker。
数据库使用 campaign NO KEY UPDATE，再按确定顺序锁参与者/Assignment；该锁允许
队伍 token 外键的 KEY SHARE，避免 team→campaign 与 campaign→team 反向等待。
仅 offensive 红席位允许选手自助切题，目标任何参与者已占用其他红队活跃对局时拒绝。
blue 查看动作不能触发资源切换，adversarial 自助切题拒绝。

此批没有启用共享比赛创建或席位权限，也没有切换实例。原有 team_id 的拓扑命名、
接入及计分投影仍待后续整体替换；不得将本批数据库/协调测试当作红蓝端到端通过。
