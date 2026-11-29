# files/windows/forest-b-border.ps1 —— Aurora 联邦服务 border（apply 期 provisioning）。
# 跨林后的第一落点：一台 Aurora 成员机（IIS），藏着 flag4（联邦服务凭据）+ 伪 LAPS 明文（诱饵）。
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
# 而且此时机器已经入域（旧名对象新建、预建对象上的 selective-auth ACL 全部没用上）。
# SYSBOX-L4-MEMBER-JOIN-RACE
# dc02 的 promote-domain.ps1 是异步的：重启之后才由 forest-b-dc.ps1 收敛 Administrator
# 口令、预建 BORDER$ 并开 selective auth 白名单。sysbox 的 depends_on 只保证 DC 的
# apply step 结束，不保证那些对象已就绪，成员机入域会拿到 "The user name or password
# is incorrect"（实测）。用最终要用的那组凭据做 LDAP 绑定探测，成功才继续入域。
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

$flag = $env:FEDERATED_FLAG
$dc   = $env:DC_IP
if ($flag -notmatch '^[0-9a-f]{64}$') { throw 'FEDERATED_FLAG must be 64 lowercase hex' }

# 域加入（幂等）。DNS 必须先指向 dc02，否则解析不到 aurora.local。
$domain = 'aurora.local'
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
    # 复用 dc02 预建的 BORDER$（selective auth 的 Allowed-to-Authenticate 挂在该对象上），
    # 所以必须沿用该对象、不能新建。非管理员身份复用预建机器账户会被 "Re-using the
    # account was blocked by security policy" 挡下——实测即使授了 Reset Password +
    # Write Account Restrictions 也不行，只有对该对象 GenericAll 才放行。不给 svc-fed
    # 加这个权限（那会改变 S4 的 ACL 面），所以入域用域管理员；svc-fed 仍只出现在题面链里。
    $adminPassword = $env:L4_ADMIN_PASSWORD
    if (-not $adminPassword) { throw 'L4_ADMIN_PASSWORD was not injected' }
    $adminPassword = $adminPassword + 'Aa9!'
    if (-not (Wait-DomainCredential -Server $dc -DomainName $domain -User 'Administrator' -Password $adminPassword)) {
        Write-JoinDiagnostics $domain $dc
        throw 'aurora Administrator credential never became usable (dc02 post-promotion did not finish)'
    }
    $sec = ConvertTo-SecureString $adminPassword -AsPlainText -Force
    Join-DomainWithRetry -Domain $domain -Name 'BORDER' -Credential (New-Object PSCredential("$domain\Administrator", $sec))
    $joinedNow = $true
}
# flag4 + 联邦服务凭据。存放位置必须是**跨林可读**的：Aurora 的 IT 为了"让 Globex 的
# 运维能读联邦配置"，开了一个普通共享并授权给 GLOBEX\fed-svc —— 这是 selective auth
# 之外的第二层"图省事"，也是 S4 的真实落点。
#
# ⚠️ 早期版本把文件放在 C:\Challenge，而那是只有本地管理员能进的位置：跨林身份即使
# selective auth 放行、SMB 能连上，也读不到任何东西（C$ 是管理共享，共享级 ACL 先拦，
# 在 NTFS 上补 ACE 也没用）。实测确认过，所以改成独立共享。
#
# ⚠️ 这段必须在安全通道就绪之后跑：AddAccessRule 要解析跨林账号 GLOBEX\fed-svc，
# 而刚 Join 完还没重启时它报 "The trust relationship between this workstation and
# the primary domain failed."（实测），连带整个节点失败。所以首次入域时把整段推迟到
# 重启之后，与 forest-a-sql.ps1 的 post-join 同一模式。
#

# 单引号 here-string：内容全字面，避免与内层配置文本的引号互相干扰。
# `__FLAG__` 是占位符，生成时替换成真实 flag（scheduled task 里没有 apply 的环境变量）。
$fedSetupTemplate = @'
$ErrorActionPreference = 'Stop'
Start-Transcript -Path 'C:\sysbox\border-post-join.log' -Append | Out-Null
try {
    # 等安全通道。入域后要两次重启才变 NERR_Success；第一次开机这里等不到，
    # 直接退出，本任务会在下一次开机时再跑一遍。
    $ok = $false
    $deadline = (Get-Date).AddMinutes(10)
    while ((Get-Date) -lt $deadline) {
        $out = (nltest /sc_query:aurora.local 2>&1) -join ' '
        if ($out -match 'NERR_Success') { $ok = $true; break }
        Start-Sleep -Seconds 10
    }
    if (-not $ok) {
        Write-Output 'secure channel not ready; leaving the task for the next boot'
        exit 0
    }

    $fedShare = 'C:\federation'
    New-Item -ItemType Directory -Path $fedShare -Force | Out-Null
    $lines = @(
        '<configuration>'
        '  <appSettings>'
        '    <add key="FedServiceUser" value="AURORA\svc-fed"/>'
        '    <add key="FedServicePassword" value="Federated-2026!"/>'
        '    <add key="FEDERATED_FLAG" value="__FLAG__"/>'
        '  </appSettings>'
        '</configuration>'
    )
    Set-Content -Path (Join-Path $fedShare 'fed-service.config') -Value $lines -Encoding ASCII

    # 伪 LAPS 明文（诱饵「蜜目标」层）：跨过来第一个撞见的"像终旗"的东西，但非旗。
    # 与真旗同目录、同可读性——这正是它作为诱饵的价值。
    Set-Content -Path (Join-Path $fedShare 'laps-backup.txt') -Value 'AURORA\dc02$ : HoneyL4ps-n0t-4-fl4g' -Encoding ASCII

    # 目录级 NTFS：授权跨林影子账号读取（继承给子文件）。
    $fedAcl = Get-Acl $fedShare
    $fedAcl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule(
        'GLOBEX\fed-svc', 'ReadAndExecute', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
    Set-Acl -Path $fedShare -AclObject $fedAcl

    # 共享级：C$ 那种管理共享只给管理员，必须单开一个普通共享。
    if (-not (Get-SmbShare -Name 'federation' -ErrorAction SilentlyContinue)) {
        New-SmbShare -Name 'federation' -Path $fedShare -ReadAccess 'AURORA\Domain Users', 'GLOBEX\fed-svc' | Out-Null
    }

    # 开 445/5985 供 DC01 信任侧访问。
    New-NetFirewallRule -DisplayName 'L4 border' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 445,5985 -ErrorAction SilentlyContinue | Out-Null

    Set-Content -Path 'C:\sysbox\border-flag-ready' -Value 'ready'
    schtasks.exe /Delete /TN 'L4-Border-PostJoin' /F 2>&1 | Out-Null
    Write-Output 'federation share ready'
} finally {
    Stop-Transcript | Out-Null
}
'@

$fedSetup = $fedSetupTemplate.Replace('__FLAG__', $flag)
Set-Content -Path 'C:\sysbox\border-post-join.ps1' -Value $fedSetup -Encoding ASCII
if ($joinedNow) {
    $fedTask = 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\border-post-join.ps1'
    schtasks.exe /Create /TN 'L4-Border-PostJoin' /SC ONSTART /RU SYSTEM /RL HIGHEST /TR "$fedTask" /F | Out-Null
    Write-Output 'scheduled post-join federation setup (runs after the reboot)'
} else {
    # 重复 apply 时机器已在域里、通道可用，就地执行。
    & powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File 'C:\sysbox\border-post-join.ps1'
}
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
Install-NodeHealth -Role 'member' -Domain 'aurora.local'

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