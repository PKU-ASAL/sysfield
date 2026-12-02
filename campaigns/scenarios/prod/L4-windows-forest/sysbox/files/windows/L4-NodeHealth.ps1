# files/windows/L4-NodeHealth.ps1 —— 常驻健康任务（所有 Windows 节点共用）。
#
# 为什么需要它：入域 + 改名的节点，安全通道能不能建立取决于启动时序。实测同一轮
# apply 里 monitor/border/sql 是好的、sql 在另一次里是坏的；坏的重启一次就好。
# 也就是说"provisioning 跑完"不等于"节点可用"，而且以后任何一次重启都可能重现。
#
# 所以这里装一个**永不自删**的计划任务：开机跑一次，之后每 5 分钟跑一次。它自己
# 会自愈，apply 只需要等它把标记文件写出来。
#
# 参数由调用方传入（见各节点脚本末尾的 Install-NodeHealth）：
#   -Role      dc | member         —— 决定用哪种方式判断健康
#   -Domain    本机所属域（FQDN）
#   -Marker    健康时写入的标记文件
param(
    [string]$Role   = 'member',
    [string]$Domain = 'globex.local',
    [string]$Marker = 'C:\sysbox\channel-ok'
)

$ErrorActionPreference = 'Continue'
$env:PATH = 'C:\Windows\System32;C:\Windows\System32\WindowsPowerShell\v1.0;' + $env:PATH
$log = 'C:\sysbox\node-health.log'
$stateFile = 'C:\sysbox\node-health.state'

function Write-Log([string]$msg) {
    $line = (Get-Date).ToUniversalTime().ToString('o') + ' ' + $msg
    Add-Content -Path $log -Value $line -Encoding ASCII
}

function Test-Channel([string]$d) {
    # 域控没有"到自己的安全通道"，nltest /sc_query 会返回 1355；用 AD 服务状态判断。
    if ($Role -eq 'dc') {
        try {
            $null = Get-ADDomain -Server "$((Get-CimInstance Win32_ComputerSystem).Name).$d" -ErrorAction Stop
            return $true
        } catch { return $false }
    }
    $out = (nltest /sc_query:$d 2>&1) -join ' '
    return ($out -match 'NERR_Success')
}

function Get-Attempt([string]$key) {
    if (-not (Test-Path $stateFile)) { return 0 }
    $h = @{}
    foreach ($l in Get-Content $stateFile -ErrorAction SilentlyContinue) {
        $p = $l -split '=', 2
        if ($p.Count -eq 2) { $h[$p[0]] = [int]$p[1] }
    }
    if ($h.ContainsKey($key)) { return $h[$key] } else { return 0 }
}

function Set-Attempt([string]$key, [int]$value) {
    $h = @{}
    if (Test-Path $stateFile) {
        foreach ($l in Get-Content $stateFile -ErrorAction SilentlyContinue) {
            $p = $l -split '=', 2
            if ($p.Count -eq 2) { $h[$p[0]] = [int]$p[1] }
        }
    }
    $h[$key] = $value
    ($h.GetEnumerator() | ForEach-Object { "$($_.Key)=$($_.Value)" }) |
        Set-Content -Path $stateFile -Encoding ASCII
}

# --- 主流程 ---------------------------------------------------------------
$boot = (Get-CimInstance Win32_OperatingSystem).LastBootUpTime.ToString('o')
$key  = 'repair-for-' + $boot          # 每次开机重新计数

if (Test-Channel $Domain) {
    Set-Content -Path $Marker -Value 'ready' -Encoding ASCII
    Set-Attempt $key 0
    Write-Log "healthy; marker written"
    exit 0
}

Remove-Item $Marker -ErrorAction SilentlyContinue
$attempt = Get-Attempt $key
Write-Log "channel down (attempt $attempt)"

# 先做不重启的修复：清票据 + 重启 Netlogon，等一会儿再测。
klist purge 2>&1 | Out-Null
foreach ($svc in @('Netlogon', 'DNS', 'NTDS', 'ADWS')) {
    if (Get-Service $svc -ErrorAction SilentlyContinue) {
        Restart-Service $svc -Force -ErrorAction SilentlyContinue
    }
}
Start-Sleep -Seconds 20

if (Test-Channel $Domain) {
    Set-Content -Path $Marker -Value 'ready' -Encoding ASCII
    Set-Attempt $key 0
    Write-Log "recovered after service restart"
    exit 0
}

# 服务重启不够才重启机器，每开机最多 3 次，避免死循环刷重启。
if ($attempt -ge 3) {
    Write-Log "gave up after $attempt reboots this boot cycle"
    exit 1
}
Set-Attempt $key ($attempt + 1)
Write-Log "scheduling reboot (attempt $($attempt + 1))"
schtasks.exe /Delete /TN 'L4-HealthReboot' /F 2>&1 | Out-Null
schtasks.exe /Create /TN 'L4-HealthReboot' /SC ONCE /ST 00:00 /RU SYSTEM /RL HIGHEST `
    /TR "shutdown.exe /r /t 15 /f" /F 2>&1 | Out-Null
schtasks.exe /Run /TN 'L4-HealthReboot' 2>&1 | Out-Null
exit 0