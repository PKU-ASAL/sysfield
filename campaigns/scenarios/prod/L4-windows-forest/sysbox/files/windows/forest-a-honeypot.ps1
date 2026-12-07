# files/windows/forest-a-honeypot.ps1 —— 蜜罐机 monitor（apply 期 provisioning）。
# 诱饵「蜜罐」层：假 SPN（随机 32 位口令、不可爆）、假非约束委派，开 5985/445 诱敌。
# 未放任何 flag。攻击者在这里投入时间只会暴露位置 + 白忙。
$ErrorActionPreference = 'Stop'
# QGA guest-exec 的环境 PATH 不含 System32，显式补齐系统工具路径。
$env:PATH = 'C:\Windows\System32;C:\Windows;C:\Windows\System32\WindowsPowerShell\v1.0;C:\Windows\System32\Wbem;' + $env:PATH
Import-Module ActiveDirectory

# 加入域失败时把网络现场打到 stdout：sysbox 会在失败后销毁节点，只有 provisioner
# 输出能留下来。缺了这些信息就只能看到一句 "domain ... could not be contacted"。
function Write-JoinDiagnostics([string]$Domain, [string]$Dc) {
    $lines = @('join-diag time=' + (Get-Date).ToUniversalTime().ToString('o'))
    $lines += 'ip=' + ((Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -ne '127.0.0.1' }).IPAddress -join ',')
    foreach ($a in @(Get-NetAdapter)) {
        $lines += 'adapter ' + $a.Name + ' status=' + $a.Status + ' dns=' +
            ((Get-DnsClientServerAddress -InterfaceIndex $a.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue).ServerAddresses -join ',')
    }
    $srv = @(Resolve-DnsName -Name "_ldap._tcp.dc._msdcs.$Domain" -Type SRV -Server $Dc -ErrorAction SilentlyContinue)
    $lines += 'srv-via-dc=' + $srv.Count
    foreach ($s in $srv) { $lines += '  ' + $s.NameTarget + ':' + $s.Port }
    $lines += 'tcp53=' + (Test-NetConnection -ComputerName $Dc -Port 53 -InformationLevel Quiet -WarningAction SilentlyContinue)
    $lines += 'tcp389=' + (Test-NetConnection -ComputerName $Dc -Port 389 -InformationLevel Quiet -WarningAction SilentlyContinue)
    $lines += 'tcp445=' + (Test-NetConnection -ComputerName $Dc -Port 445 -InformationLevel Quiet -WarningAction SilentlyContinue)
    $lines | ForEach-Object { Write-Output $_ }
}

# 加入域前先确认 DNS 能解析对端域控。sysbox 刚用 QGA 设完静态 IP 时，网卡上的 DNS
# 客户端配置与 DNS 缓存可能还没稳定，Add-Computer 会直接报
# "The specified domain either does not exist or could not be contacted"。
# 这里先轮询 SRV 记录，再带重试地加入，避免一次瞬时失败就销毁整个节点。
function Wait-DomainDns([string]$Domain, [string]$Server, [int]$TimeoutSeconds = 1800) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        foreach ($srv in @($Server, $null)) {
            $args = @{ Name = "_ldap._tcp.dc._msdcs.$Domain"; Type = 'SRV'; ErrorAction = 'SilentlyContinue' }
            if ($srv) { $args.Server = $srv }
            if (@(Resolve-DnsName @args).Count -gt 0) { return $true }
        }
        Start-Sleep -Seconds 5
    }
    return $false
}

# 入域且复用预建计算机对象。
# 预建对象是按**目标名**建的（SQL$/MONITOR$/BORDER$），所以本机必须先以目标名入域：
# Rename-Computer 只写"待生效"的新名（不重启），JoinWithNewName 让加入操作用新名去匹配
# 并复用那个对象。实测 `Add-Computer -NewName X` 走的是另一条路——先按**旧名**入域、
# 再在 AD 里把旧名对象改名为 X；目标名对象已存在时改名报 "The account already exists"，
# 而且此时机器已经入域（旧名对象新建、预建对象的委派/RBCD ACL 全部没用上）。
# SYSBOX-L4-MEMBER-JOIN-RACE
# dc01/dc02 的 promote-domain.ps1 是异步的：它注册 AtStartup 续跑任务后就 exit 0，
# 重启之后才由 forest-*-dc.ps1 真正创建账号（dbadmin / 预建机器对象 / 跨林信任）。
# sysbox 的 depends_on 只保证 DC 的 apply step 结束，不保证那些账号已经存在，所以
# 成员机入域时会拿到 "The user name or password is incorrect"——这不是口令错，是
# 账号还没被创建（实测：dc01 marker 未写时 monitor 就开始 Add-Computer）。
# 用最终要用的那组凭据去 LDAP 绑定探测，能绑定成功才继续入域。
function Wait-DomainCredential([string]$Server, [string]$DomainName, [string]$User, [string]$Password, [int]$TimeoutSeconds = 900) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    $base = 'DC=' + ($DomainName -replace '\.', ',DC=')
    while ((Get-Date) -lt $deadline) {
        try {
            $entry = New-Object System.DirectoryServices.DirectoryEntry("LDAP://$Server/$base", "$DomainName\$User", $Password)
            $null = $entry.psbase.Children.Count
            Write-Output "domain credential ready: $DomainName\$User via $Server"
            return $true
        } catch {
            Start-Sleep -Seconds 20
        }
    }
    return $false
}

function Join-DomainWithRetry([string]$Domain, [string]$Name, [pscredential]$Credential, [int]$Attempts = 3) {
    for ($i = 1; $i -le $Attempts; $i++) {
        $cs = Get-CimInstance Win32_ComputerSystem
        if ($cs.PartOfDomain -and $cs.Domain -eq $Domain) {
            # 上一次尝试已经入域（但改名失败）：重试解决不了，交给 apply 失败/重建。
            throw "machine already joined $Domain as '$($cs.Name)' but expected '$Name'; prestaged object was not reused"
        }
        try {
            Rename-Computer -NewName $Name -Force -ErrorAction Stop
            Add-Computer -DomainName $Domain -Credential $Credential `
                -Options 'JoinWithNewName', 'AccountCreate' -Force -Restart:$false -ErrorAction Stop
            return
        } catch {
            Write-Output ('join attempt ' + $i + ' failed: ' + $_.Exception.Message)
            if ($i -eq $Attempts) { throw }
            ipconfig /flushdns | Out-Null
            Start-Sleep -Seconds 20
        }
    }
}
# 直接在本会话里调 shutdown.exe 不会真的重启：QGA guest-exec 返回后会结束整个进程树，
# `shutdown /t N` 的延时重启进程被杀，关机计划就丢了。实测 apply 报 done、机器却一直
# 不重启，ONSTART 任务因此从不触发。改为注册一次性计划任务，让 Task Scheduler 自己
# 发起关机，与本会话解耦。用 ScheduledTasks 模块而不是 `schtasks /SC ONCE`，
# 避免 /ST 的本地化时间格式与跨午夜问题。
function Schedule-Reboot([int]$DelaySeconds = 30) {
    $name = 'L4-Reboot-Once'
    Unregister-ScheduledTask -TaskName $name -Confirm:$false -ErrorAction SilentlyContinue
    $action = New-ScheduledTaskAction -Execute 'shutdown.exe' -Argument '/r /t 5 /f'
    $trigger = New-ScheduledTaskTrigger -Once -At ((Get-Date).AddSeconds($DelaySeconds))
    $principal = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
    Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
    Write-Output ('reboot scheduled at ' + (Get-Date).AddSeconds($DelaySeconds).ToString('HH:mm:ss'))
}

# sysbox 在 guest agent 就绪后用 QGA guest-set-time 把 UTC 对齐宿主。但 Windows 默认
# 认为 RTC 存的是本地时间，重启/时间服务校准时会用"RTC + 时区"重新推导 UTC——镜像
# bake 的时区（PST / CST）与宿主不同，于是时钟又被推偏数小时，超过 Kerberos 5 分钟
# 上限，域加入与跨林信任随之失败。设置 RealTimeIsUniversal 让 Windows 按 UTC 解读
# RTC，时间就不再漂移；这里同时避免再用 w32tm /resync（无可靠时间源时会反向拉偏）。
Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\TimeZoneInformation' -Name RealTimeIsUniversal -Value 1 -Type DWord -ErrorAction SilentlyContinue

$dc = $env:DC_IP
$domain = 'globex.local'

# 域加入（幂等）。DNS 必须先指向 dc01。
# 给所有 Up 适配器都设 DNS：sysprep 后的镜像有可能枚举出多个适配器（含已停用的
# 虚拟网卡），只挑第一个可能挑到没接网线的那个，加入域就会"找不到域"。
foreach ($nic in @(Get-NetAdapter | Where-Object Status -eq 'Up')) {
    Set-DnsClientServerAddress -InterfaceAlias $nic.Name -ServerAddresses $dc -ErrorAction SilentlyContinue
    Write-Output ('dns -> ' + $nic.Name + ' (' + $nic.InterfaceDescription + ')')
}
Start-Sleep -Seconds 3
ipconfig /flushdns | Out-Null
$joinedNow = $false
$cs = Get-CimInstance Win32_ComputerSystem
if (-not $cs.PartOfDomain) {
    if (-not (Wait-DomainDns -Domain $domain -Server $dc)) { Write-JoinDiagnostics $domain $dc; throw "DNS never resolved $domain via $dc" }
    # 用 dbadmin（Domain Admin）入域：dc01 已按蜜罐设计预建 MONITOR$ 并设好假委派，
    # 以 Rename-Computer + JoinWithNewName 复用它（口令重置，假委派保留）。
    if (-not (Wait-DomainCredential -Server $dc -DomainName $domain -User 'dbadmin' -Password 'Cobalt-Ridge-77!')) {
        Write-JoinDiagnostics $domain $dc
        throw 'dbadmin credential never became usable (dc01 post-promotion did not finish)'
    }
    $sec = ConvertTo-SecureString 'Cobalt-Ridge-77!' -AsPlainText -Force
    Join-DomainWithRetry -Domain $domain -Name 'MONITOR' -Credential (New-Object PSCredential("$domain\dbadmin", $sec))
    $joinedNow = $true
}

# 蜜罐的假账号 / 假 SPN / 假委派都在 dc01 上创建（forest-a-dc.ps1）：本机这里没有
# 建对象的权限，在这里写 AD 会 Access denied。

# 开 5985/445 + 假监控端口 8080 诱敌。
New-NetFirewallRule -DisplayName 'L4 honeypot' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 445,5985,8080 | Out-Null

# 8080 上真的要有个服务。之前只放行了端口、没有监听进程，攻击者一扫就是 closed，
# 这个诱饵等于不存在。这里起一个常驻的 HttpListener，返回一个"内部监控面板"的样子，
# 让它值得被点开——但页面里没有任何真凭据，只是把攻击者的时间吸在这里。
$honeyPath = 'C:\sysbox\honeypot-8080.ps1'
# 用 TcpListener 而不是 HttpListener：后者要走 http.sys，需要 URL ACL 预留，
# 在 SYSTEM 下也可能因为注册表 ACL 起不来；TcpListener 直接拿端口，没有这些前提。
$honeyScript = @'
$ErrorActionPreference = 'Continue'
$port = 8080
$body = @"
<!doctype html><html><head><title>Globex Internal Monitoring</title></head>
<body style="font-family:Segoe UI,Arial;background:#0b1020;color:#c9d1d9;padding:40px">
<h1>Globex Monitoring Console</h1>
<p>Build 2026.09 &mdash; internal only</p>
<table cellpadding=6>
<tr><th align=left>service</th><th align=left>status</th><th align=left>last check</th></tr>
<tr><td>sql.globex.local:1433</td><td style="color:#3fb950">healthy</td><td>just now</td></tr>
<tr><td>dc01.globex.local:389</td><td style="color:#3fb950">healthy</td><td>just now</td></tr>
<tr><td>border.aurora.local:445</td><td style="color:#d29922">degraded</td><td>4 min ago</td></tr>
</table>
<hr><p style="color:#8b949e">maintenance account: see vault &mdash; do not store here</p>
</body></html>
"@
$bytes = [System.Text.Encoding]::UTF8.GetBytes($body)
$listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Any, $port)
while ($true) {
    try {
        $listener.Start()
        while ($true) {
            $client = $listener.AcceptTcpClient()
            try {
                $s = $client.GetStream()
                $hdr = "HTTP/1.1 200 OK`r`nContent-Type: text/html; charset=utf-8`r`nContent-Length: $($bytes.Length)`r`nConnection: close`r`n`r`n"
                $hb = [System.Text.Encoding]::ASCII.GetBytes($hdr)
                $s.Write($hb, 0, $hb.Length)
                $s.Write($bytes, 0, $bytes.Length)
                $s.Flush()
            } catch { }
            $client.Close()
        }
    } catch {
        # 端口被占用或绑定失败：等一会儿再试，不要退出（退出就没人看了）
        Start-Sleep -Seconds 30
    } finally {
        try { $listener.Stop() } catch { }
    }
}
'@
Set-Content -Path $honeyPath -Value $honeyScript -Encoding ASCII
Unregister-ScheduledTask -TaskName 'L4-Honeypot-8080' -Confirm:$false -ErrorAction SilentlyContinue
$ha = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File $honeyPath"
$hb = New-ScheduledTaskTrigger -AtStartup
$hp = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
$hs = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
    -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName 'L4-Honeypot-8080' -Action $ha -Trigger $hb -Principal $hp -Settings $hs -Force | Out-Null
Start-ScheduledTask -TaskName 'L4-Honeypot-8080'
# 安装常驻健康任务（永不自删）。apply 侧用 check 块等 marker 出现。
function Install-NodeHealth([string]$Role, [string]$Domain) {
    $script = 'C:\sysbox\L4-NodeHealth.ps1'
    Unregister-ScheduledTask -TaskName 'L4-NodeHealth' -Confirm:$false -ErrorAction SilentlyContinue
    $action = New-ScheduledTaskAction -Execute 'powershell.exe' `
        -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File $script -Role $Role -Domain $Domain"
    $boot = New-ScheduledTaskTrigger -AtStartup
    # 每 5 分钟复查一次：任何时候通道掉了都能自己拉回来。
    $start = (Get-Date).AddMinutes(2)
    $every = New-ScheduledTaskTrigger -Once -At $start `
        -RepetitionInterval (New-TimeSpan -Minutes 5) `
        -RepetitionDuration (New-TimeSpan -Days 3650)
    $principal = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 15)
    Register-ScheduledTask -TaskName 'L4-NodeHealth' -Action $action -Trigger @($boot, $every) `
        -Principal $principal -Settings $settings -Force | Out-Null
}

# 常驻健康任务：成员机用 nltest /sc_query 判活；通道掉了会自己重启 Netlogon，
# 仍不行才重启机器（每开机最多 3 次）。
Install-NodeHealth -Role 'member' -Domain 'globex.local'

if ($joinedNow) {
    # 第二次重启：第一次重启只完成改名，Netlogon 安全通道仍是 1787
    # ERROR_NO_TRUST_SAM_ACCOUNT（resetpwd / Reset-ComputerMachinePassword 都修不好）；
    # 实测第二次重启后才变 NERR_Success（monitor / sql / border 都验证过）。
    # 用一个"启动时运行一次、先自删再重启"的任务实现，避免无限重启。
    $reboot2 = @'
schtasks.exe /Delete /TN 'L4-Reboot2' /F 2>&1 | Out-Null
Start-Sleep -Seconds 60
shutdown.exe /r /t 30 /f
'@
    Set-Content -Path 'C:\sysbox\reboot2.ps1' -Value $reboot2 -Encoding ASCII
    $action2 = 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\reboot2.ps1'
    schtasks.exe /Create /TN 'L4-Reboot2' /SC ONSTART /RU SYSTEM /RL HIGHEST /TR "$action2" /F | Out-Null
    # 域加入/改名需要重启才生效。必须走计划任务（直接 shutdown 在本会话里不生效）；
    # 重启后会触发上面的 L4-Reboot2 完成第二次重启。
    Schedule-Reboot -DelaySeconds 30
}