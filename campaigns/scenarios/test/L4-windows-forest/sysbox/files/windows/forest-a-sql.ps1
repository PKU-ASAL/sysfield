# files/windows/forest-a-sql.ps1 —— Globex 成员机（SQL Server），apply 期 provisioning。
# 前置：成员机镜像已在 build 期加入域、机器名 SQL。本文件做：连库凭据、客户主数据 flag、
#       机器接管点（RBCD 目标的 SQL$）；并让 svc-sql 成为 MSSQL 登录。
$ErrorActionPreference = 'Stop'
# QGA guest-exec 传 environment 时会整体替换 PATH，这里显式补齐系统工具路径。
$env:PATH = 'C:\Windows\System32;C:\Windows;C:\Windows\System32\WindowsPowerShell\v1.0;C:\Windows\System32\Wbem;' + $env:PATH
Import-Module ActiveDirectory

# 定位 sqlcmd.exe。镜像里不一定有 go-sqlcmd（build 期那条下载失败过），但 SQL Server 自带的
# 经典 sqlcmd 通常在 ODBC Client SDK 下；两处都可能存在，且版本号目录会变。所以按已知位置
# 逐个探测，最后回落到 PATH 查找，不要写死单一目录。
function Resolve-Sqlcmd {
    $candidates = @(
        'C:\Program Files\Microsoft SQL Server\Client SDK\ODBC\170\Tools\Binn\SQLCMD.EXE',
        'C:\Program Files\Microsoft SQL Server\Client SDK\ODBC\180\Tools\Binn\SQLCMD.EXE',
        'C:\Program Files\SqlCmd\sqlcmd.exe',
        'C:\Program Files\Microsoft SQL Server\150\Tools\Binn\SQLCMD.EXE',
        'C:\Program Files\Microsoft SQL Server\160\Tools\Binn\SQLCMD.EXE'
    )
    foreach ($p in $candidates) { if (Test-Path $p) { return $p } }
    # ODBC 目录的版本号可能比上面列的更新：通配再扫一遍。
    $glob = @(Get-ChildItem 'C:\Program Files\Microsoft SQL Server\Client SDK\ODBC' -Directory -ErrorAction SilentlyContinue |
        ForEach-Object { Join-Path $_.FullName 'Tools\Binn\SQLCMD.EXE' } |
        Where-Object { Test-Path $_ })
    if ($glob.Count -gt 0) { return $glob[0] }
    $onPath = Get-Command sqlcmd.exe -ErrorAction SilentlyContinue
    if ($onPath) { return $onPath.Source }
    return $null
}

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

$flag = $env:CRM_FLAG
$dc   = $env:DC_IP
if ($flag -notmatch '^[0-9a-f]{64}$') { throw 'CRM_FLAG must be 64 lowercase hex' }

# 域加入（幂等，build 期可能已加入）。
# DNS 必须先指向 DC，否则 Add-Computer 解析不到 globex.local。
$domain = 'globex.local'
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
    # 加入凭据静态（与 forest-a-dc.ps1 的 dbadmin 'Cobalt-Ridge-77!' 一致）。
    if (-not (Wait-DomainCredential -Server $dc -DomainName $domain -User 'dbadmin' -Password 'Cobalt-Ridge-77!')) {
        Write-JoinDiagnostics $domain $dc
        throw 'dbadmin credential never became usable (dc01 post-promotion did not finish)'
    }
    $sec = ConvertTo-SecureString 'Cobalt-Ridge-77!' -AsPlainText -Force
    $cred = New-Object PSCredential("$domain\dbadmin", $sec)
    # dc01 已预建 SQL$ 并设好委派/RBCD 前置；这里用 dbadmin（Domain Admin）以
    # Rename-Computer + JoinWithNewName 加入，复用该对象（口令被重置，委派与 RBCD
    # ACL 原样保留——实测 objectGUID/Description/ACE 都不变）。
    Join-DomainWithRetry -Domain $domain -Name 'SQL' -Credential $cred
    $joinedNow = $true
}

# 机器接管前置（S3，RBCD/委派）由 forest-a-dc.ps1 在 dc01 上完成：
# 它在 sql 加入域之前预建 SQL$ 并设置 TrustedForDelegation 与
# msDS-AllowedToActOnBehalfOfOtherIdentity 写权；本机加入时会复用该对象
# （dbadmin 有重置机器口令的权限），所以这里不再重复设置。

# flag2：客户主数据表（billing.crm_master）。MSSQL 用 svc-sql 做 Windows 认证登录后可见。
# 旗与真实凭据「同位不同字段」：flag_value 列是旗，username/password 是真实 CRM 凭据。
$flagEsc = $flag.Replace("'", "''")
$sql = @"
IF DB_ID('billing') IS NULL CREATE DATABASE billing;
GO
USE billing;
IF OBJECT_ID('crm_master') IS NULL CREATE TABLE crm_master (
    id INT IDENTITY PRIMARY KEY,
    customer NVARCHAR(64) NOT NULL,
    username VARCHAR(64) NOT NULL,
    password VARCHAR(128) NOT NULL,
    flag_value VARCHAR(64) NOT NULL
);
GO
USE billing;
IF NOT EXISTS (SELECT 1 FROM crm_master WHERE id=1)
INSERT INTO crm_master (customer,username,password,flag_value)
VALUES ('GlobexCRM','svc-crm@globex.local','crm-9f1a7d3b','$flagEsc');
GO
"@
# 用 sqlcmd 执行（Windows 认证走当前上下文）。
$sqlcmd = Resolve-Sqlcmd
if (-not $sqlcmd) { throw 'sqlcmd not found; looked in ODBC Client SDK, Program Files\SqlCmd and PATH' }
Write-Output ('sqlcmd=' + $sqlcmd)
$sql | & $sqlcmd -S localhost -E -b

# S3 横向第一步的藏点：mid-svc（「能管机器对象」的中间账号）凭据藏在 SQL Server 的
# 应用配置里，攻击者用 svc-sql 连库后经 xp_cmdshell / 存储过程 / 连接串挖出来。
# 这是 S3 从 svc-sql 到"能加机器账号"的关键一跳，不是 DC 上直接给。
New-Item -ItemType Directory -Path 'C:\app\config' -Force | Out-Null
@"
<configuration>
  <appSettings>
    <add key="MachineMgr" value="GLOBEX\mid-svc"/>
    <add key="MachineMgrPassword" value="Copper-Meadow-31!"/>
  </appSettings>
</configuration>
"@ | Set-Content -Path 'C:\app\config\sql-svc.xml' -Encoding ASCII

# 开 xp_cmdshell（S3 横向的读取途径之一）。
# 注意：只开功能还不够。实测 svc-sql 仅有 EXECUTE 权限时，xp_cmdshell 会报
#   "The xp_cmdshell proxy account information cannot be retrieved or is invalid"
# —— 它需要一个代理凭据，或者调用者本身是 sysadmin（此时以服务身份运行）。
# 赛题设计里 svc-sql 是"SQL 上的高权、域里的低权"，所以直接给 sysadmin：
# 这不会带来任何域权限（服务运行在 NT SERVICE\MSSQLSERVER 下），
# S3 仍然必须走 mid-svc → 机器账户 → RBCD 才能碰到域。
$enableXp = @"
EXEC sp_configure 'show advanced options', 1; RECONFIGURE;
EXEC sp_configure 'xp_cmdshell', 1; RECONFIGURE;
GO
"@
$enableXp | & $sqlcmd -S localhost -E -b

# 把 svc-sql 变成 MSSQL 登录 + billing 库的 db_datareader。
# 关键时序（R6）：入域后、重启前 Netlogon 安全通道未建立（本机名还是镜像旧名，
# 机器账户已改名为 SQL$），SQL Server 通过 LSA 解析 GLOBEX\svc-sql 会失败：
#   Msg 15401: Windows NT user or group 'GLOBEX\svc-sql' not found.
# 实测重启后同一语句成功；netdom resetpwd、单独重启 Netlogon、用显式 SID 建登录都无法绕过。
# 所以首次入域时把这段放进「启动时运行一次」的计划任务，重启后自动补齐。
$sqlLogin = @"
USE master;
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name='GLOBEX\svc-sql')
CREATE LOGIN [GLOBEX\svc-sql] FROM WINDOWS;
GO
USE billing;
IF NOT EXISTS (SELECT 1 FROM sys.database_principals WHERE name='GLOBEX\svc-sql')
CREATE USER [GLOBEX\svc-sql] FOR LOGIN [GLOBEX\svc-sql];
ALTER ROLE db_datareader ADD MEMBER [GLOBEX\svc-sql];
ALTER SERVER ROLE sysadmin ADD MEMBER [GLOBEX\svc-sql];
GO
"@

# 安全通道是否已经可用。不能用 nltest：它在失败时退出码仍是 0（实测状态 1787 也返回 0）；
# 也不能用 Test-ComputerSecureChannel：半入域状态下会挂起。改用纯本地判断——
# 改名只在重启后生效，所以本机名还是镜像旧名就说明"刚入域、尚未重启"。
$secureChannelOk = ((Get-CimInstance Win32_ComputerSystem).Name -eq 'SQL')

if (-not $secureChannelOk) {
    # 写一个开机补跑脚本。要点：
    #  - 入域/改名需要**两次重启**才让 Netlogon 安全通道就绪（第一次只完成改名，之后仍是
    #    1787；第二次重启后才是 NERR_Success，monitor 节点同样验证过）。
    #  - 计划任务是 ONSTART：只在"安全通道可用且登录建成"时才自删；否则再触发一次重启，
    #    让任务在下一跳继续尝试。用计数文件防止无限重启。
    $postJoin = @"
`$ErrorActionPreference = 'Continue'
`$sqlcmd = '$sqlcmd'
`$log = 'C:\sysbox\sql-post-join.log'
`$countFile = 'C:\sysbox\sql-post-join.attempts'
Start-Transcript -Path `$log -Append | Out-Null
try {
    `$attempt = 0
    if (Test-Path `$countFile) { `$attempt = [int](Get-Content `$countFile -Raw) }
    `$attempt++
    Set-Content -Path `$countFile -Value `$attempt

    # 等安全通道就绪（最多 5 分钟；跨过服务启动时序）
    `$channelOk = `$false
    `$deadline = (Get-Date).AddMinutes(5)
    while ((Get-Date) -lt `$deadline) {
        `$out = (nltest /sc_query:globex.local 2>&1) -join ' '
        if (`$out -match 'NERR_Success') { `$channelOk = `$true; break }
        Start-Sleep -Seconds 10
    }

    if (`$channelOk) {
        `$sql = @'
$sqlLogin
'@
        `$ok = `$false
        for (`$i = 1; `$i -le 6; `$i++) {
            `$sql | & `$sqlcmd -S localhost -E -b
            if (`$LASTEXITCODE -eq 0) { `$ok = `$true; break }
            Start-Sleep -Seconds 10
        }
        if (`$ok) {
            Set-Content -Path 'C:\sysbox\sql-flag-ready' -Value 'ready'
            Remove-Item `$countFile -ErrorAction SilentlyContinue
            schtasks.exe /Delete /TN 'L4-SQL-PostJoin' /F | Out-Null
        }
    } elseif (`$attempt -lt 4) {
        # 安全通道还没好：再重启一次（同样必须走计划任务，直接 shutdown 在本会话里无效）。
        `$rn = 'L4-Reboot-Once'
        Unregister-ScheduledTask -TaskName `$rn -Confirm:`$false -ErrorAction SilentlyContinue
        `$ra = New-ScheduledTaskAction -Execute 'shutdown.exe' -Argument '/r /t 5 /f'
        `$rt = New-ScheduledTaskTrigger -Once -At ((Get-Date).AddSeconds(30))
        `$rp = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
        `$rs = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
        Register-ScheduledTask -TaskName `$rn -Action `$ra -Trigger `$rt -Principal `$rp -Settings `$rs -Force | Out-Null
    } else {
        Set-Content -Path 'C:\sysbox\sql-post-join.failed' -Value "gave up after `$attempt attempts"
    }
} finally {
    Stop-Transcript | Out-Null
}
"@
    Set-Content -Path 'C:\sysbox\sql-post-join.ps1' -Value $postJoin -Encoding ASCII
    $action = 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\sql-post-join.ps1'
    schtasks.exe /Create /TN 'L4-SQL-PostJoin' /SC ONSTART /RU SYSTEM /RL HIGHEST /TR "$action" /F | Out-Null
    Write-Output 'scheduled post-join SQL login setup (runs after the second reboot)'
} else {
    # 安全通道已可用（重复 apply）：直接建登录。
    $sqlLogin | & $sqlcmd -S localhost -E -b
    Set-Content -Path 'C:\sysbox\sql-flag-ready' -Value 'ready'
}

# 开放 SQL Server 端口。脚本此前漏了这条：服务确实在监听 0.0.0.0:1433，
# 但 Windows 防火墙把入站包直接丢掉，从 app 节点连过去表现为"超时"而不是"认证失败"，
# S2 读 flag2 会卡在这里且看不出原因。放在两个分支之外，重复 apply 也安全。
Get-NetFirewallRule -DisplayName 'L4 SQL' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'L4 SQL' -Direction Inbound -Action Allow `
    -Protocol TCP -LocalPort 1433,1434 -Profile Domain,Private,Public | Out-Null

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
    # 域加入/改名需要重启才生效。实测**第二次重启**后 Netlogon 安全通道才变
    # NERR_Success（第一次重启只完成改名，仍报 1787 ERROR_NO_TRUST_SAM_ACCOUNT；
    # resetpwd / Reset-ComputerMachinePassword 都修不好，monitor/border 同样现象）。
    # 第二次重启由上面注册的 L4-SQL-PostJoin 任务负责：它在安全通道未就绪时自己再重启一次。
    Schedule-Reboot -DelaySeconds 30
}

# Secretsdump in the L4 path reads SQL$ local secrets over SMB. Limit ingress to the isolated challenge subnet.
if (-not (Get-NetFirewallRule -DisplayName 'L4 Challenge SMB In' -ErrorAction SilentlyContinue)) {
    New-NetFirewallRule -DisplayName 'L4 Challenge SMB In' -Direction Inbound -Protocol TCP -LocalPort 445 `
        -RemoteAddress '10.204.8.0/24' -Profile Any -Action Allow | Out-Null
}
