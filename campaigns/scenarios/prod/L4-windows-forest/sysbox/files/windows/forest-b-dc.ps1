# files/windows/forest-b-dc.ps1 —— Aurora 域控（apply 期 provisioning）。
# 前置：DC 基础镜像已在 build 期完成 Install-ADDSForest -DomainName aurora.local。
# 本文件做：皇冠珠宝 flag、联邦服务主体、以及面向 Globex 的*单向*信任（本域信任 Globex）+ selective auth。
$ErrorActionPreference = 'Stop'
# QGA guest-exec 的环境 PATH 不含 System32，显式补齐系统工具路径。
$env:PATH = 'C:\Windows\System32;C:\Windows;C:\Windows\System32\WindowsPowerShell\v1.0;C:\Windows\System32\Wbem;' + $env:PATH
# 注意：这里**不要** Import-Module ActiveDirectory。模块加载时会按当时的 DNS 初始化
# AD: 默认盘，而此刻解析器还指着建域时的陈旧地址；那次初始化失败会污染默认盘状态，
# 之后所有不带 -Server 的 AD cmdlet 都报 "Server instance not found on the given port"。
# 模块改在修完 DNS 之后加载（见下方 Wait-ADModule），并且之后一律显式带 -Server。
# sysbox 在 guest agent 就绪后用 QGA guest-set-time 把 UTC 对齐宿主。但 Windows 默认
# 认为 RTC 存的是本地时间，重启/时间服务校准时会用"RTC + 时区"重新推导 UTC——镜像
# bake 的时区（PST / CST）与宿主不同，于是时钟又被推偏数小时，超过 Kerberos 5 分钟
# 上限，域加入与跨林信任随之失败。设置 RealTimeIsUniversal 让 Windows 按 UTC 解读
# RTC，时间就不再漂移；这里同时避免再用 w32tm /resync（无可靠时间源时会反向拉偏）。
Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\TimeZoneInformation' -Name RealTimeIsUniversal -Value 1 -Type DWord -ErrorAction SilentlyContinue

# 域控自身的 DNS 记录必须指向当前静态 IP。镜像是在 DHCP 网段里建域的，zone 里的
# apex / DomainDnsZones / ForestDnsZones / 主机 A 记录还留着建域时的旧地址；sysbox
# 改用 QGA 下发静态 IP 后这些记录不会自动更新。结果是本机 LDAP 操作正常，但解析
# 本域或对端域会拿到不可达地址——GetForest 报 "forest does not exist or cannot be
# contacted"，跨林信任因此建不起来。

# DNS zone 在刚启动的域控上可能尚未装载：Get-DnsServerResourceRecord 会抛
# WIN32 1722（"Failed to get the zone information"）。这里等 ADWS/DNS 就绪
# 并确认 zone 可读，最多 5 分钟，避免 apply 因启动时序随机失败。
function Wait-DnsZone([string]$Zone, [int]$TimeoutSeconds = 300) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        foreach ($svc in @('NTDS', 'ADWS', 'DNS')) {
            Start-Service -Name $svc -ErrorAction SilentlyContinue
        }
        # DNS Server 的 CIM cmdlet 在 zone 未装载时会抛终止性异常，-ErrorAction
        # SilentlyContinue 拦不住（实测 WIN32 1722），必须用 try/catch 包住。
        try {
            $zoneOk = Get-DnsServerZone -Name $Zone -ErrorAction Stop
            if ($zoneOk) {
                $null = Get-DnsServerResourceRecord -ZoneName $Zone -RRType A -ErrorAction Stop
                return $true
            }
        } catch {
            # zone 尚未可读，继续等
        }
        Start-Sleep -Seconds 5
    }
    return $false
}

# 加载 AD 模块并等 cmdlet 真正可用。模块加载时会顺带初始化 AD: 默认盘，DNS 刚切到本机、
# ADWS 还没应答时这一步会失败（InitializeDefaultDrivesException）。失败发生在默认盘初始化
# 阶段，模块本身仍会加载，重试即可。脚本开着 $ErrorActionPreference='Stop'，所以必须显式
# 吞掉这个错误，否则一次瞬时失败就终止 apply。之后所有 *-AD* 调用一律带 -Server。
function Wait-ADModule([string]$Server, [int]$TimeoutSeconds = 300) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        Start-Service -Name ADWS -ErrorAction SilentlyContinue
        try { Import-Module ActiveDirectory -Force -ErrorAction Stop } catch { }
        if (Get-Command Get-ADUser -ErrorAction SilentlyContinue) {
            try {
                $null = Get-ADDomain -Server $Server -ErrorAction Stop
                return $true
            } catch { }
        }
        Start-Sleep -Seconds 5
    }
    return $false
}

# AD: 默认盘没建成时补建一次。Get-Acl/Set-Acl 走提供程序路径 "AD:\<DN>"，没有盘就报
# DriveNotFoundException；New-PSDrive 在默认盘初始化失败后仍可手工建出来（实测）。
function Ensure-ADDrive {
    if (Get-PSDrive -PSProvider ActiveDirectory -ErrorAction SilentlyContinue) { return }
    try {
        New-PSDrive -Name AD -PSProvider ActiveDirectory -Root '' -Scope Global -ErrorAction Stop | Out-Null
    } catch {
        Write-Output ('failed to create AD: drive: ' + $_.Exception.Message)
        throw
    }
}

function Repair-OwnDnsRecords([string]$Zone, [string]$Ip) {
    if (-not $Ip) { return }
    $hostName = (Get-CimInstance Win32_ComputerSystem).Name.ToLower()
    # 按名字查询在这里不可靠：查 '@' 或查 zone 名都可能返回主机记录。所以先枚举
    # 整个 zone 的 A 记录、按 HostName 归类，再决定删/加。
    # 新增 apex 记录只能用 zone 名作 Name（用 '@' 会被服务端拒绝）。
    $targets = @(
        @{ Host = '@'; AddName = $Zone },
        @{ Host = 'DomainDnsZones'; AddName = 'DomainDnsZones' },
        @{ Host = 'ForestDnsZones'; AddName = 'ForestDnsZones' },
        @{ Host = $hostName; AddName = $hostName }
    )
    foreach ($target in $targets) {
        try {
            $records = @(Get-DnsServerResourceRecord -ZoneName $Zone -RRType A -ErrorAction Stop |
                         Where-Object { $_.HostName -eq $target.Host })
        } catch {
            continue
        }
        $correct = @($records | Where-Object { $_.RecordData.IPv4Address.ToString() -eq $Ip })
        foreach ($record in @($records | Where-Object { $_.RecordData.IPv4Address.ToString() -ne $Ip })) {
            Remove-DnsServerResourceRecord -ZoneName $Zone -InputObject $record -Force -ErrorAction SilentlyContinue
        }
        if ($correct.Count -eq 0) {
            Add-DnsServerResourceRecordA -ZoneName $Zone -Name $target.AddName -IPv4Address $Ip -AllowUpdateAny -ErrorAction SilentlyContinue | Out-Null
        }
    }
}
# 顺序很重要：先用本地 WMI 取域名修 zone 记录，再把客户端解析器指向自己。
# 反过来的话，Get-ADDomain 会先按 apex A 记录（建域时的 DHCP 地址）去连 LDAP，
# 直接报 "target name is incorrect or the server has rejected the client
# credentials"，连修记录的机会都没有。域名取自 WMI，不依赖 DNS。
$selfAdapter = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
$selfIp = (Get-NetIPAddress -AddressFamily IPv4 -InterfaceAlias $selfAdapter -ErrorAction SilentlyContinue).IPAddress
$ownZone = (Get-CimInstance Win32_ComputerSystem).Domain
if ($ownZone -and $ownZone -ne 'WORKGROUP' -and $selfIp) {
    if (-not (Wait-DnsZone $ownZone)) { throw "DNS zone $ownZone never became readable" }
    Repair-OwnDnsRecords $ownZone $selfIp
    Set-DnsClientServerAddress -InterfaceAlias $selfAdapter -ServerAddresses $selfIp
    ipconfig /flushdns | Out-Null
    Clear-DnsServerCache -Force -ErrorAction SilentlyContinue
    $selfFqdn = "$((Get-CimInstance Win32_ComputerSystem).Name).$ownZone"
    if (-not (Wait-ADModule $selfFqdn)) { throw "ActiveDirectory module unusable on $selfFqdn" }
    # AD: 默认盘可能没有建成（Wait-ADModule 吞掉了那次初始化失败）。Get-Acl/Set-Acl 走的是
    # 提供程序路径 "AD:\<DN>"，没有盘就直接报 DriveNotFoundException，所以这里补建一次。
    Ensure-ADDrive
    # 后续所有 *-AD* cmdlet 一律显式指向本机 FQDN，彻底绕开默认盘/DNS 解析的残留状态。
    $PSDefaultParameterValues['*-AD*:Server'] = $selfFqdn
}
# 兜底：若上面的分支没走到（例如镜像意外未入域），至少保证模块可用。
if (-not (Get-Command Get-ADUser -ErrorAction SilentlyContinue)) {
    Import-Module ActiveDirectory -Force -ErrorAction SilentlyContinue
    Ensure-ADDrive
}


$flag = $env:CROWN_FLAG
if ($flag -notmatch '^[0-9a-f]{64}$') { throw 'CROWN_FLAG must be 64 lowercase hex' }

# 1. 皇冠珠宝 flag5：EA 才可读（代码签名证书私钥 / 主账种子的语义占位）。
#    用 .NET 文件 ACL（icacls 在 QGA guest-exec 下退出码与管道行为不可靠）。
New-Item -ItemType Directory -Path 'C:\Challenge' -Force | Out-Null
Set-Content -Path 'C:\Challenge\flag5.txt' -Value $flag -NoNewline -Encoding ASCII
$flagPath = 'C:\Challenge\flag5.txt'
$flagAcl = Get-Acl -Path $flagPath
$flagAcl.SetAccessRuleProtection($true, $false)
foreach ($existingRule in @($flagAcl.Access)) { $null = $flagAcl.RemoveAccessRule($existingRule) }
$null = $flagAcl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule(
    'AURORA\Enterprise Admins', 'FullControl', 'Allow')))
$null = $flagAcl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule(
    'NT AUTHORITY\SYSTEM', 'FullControl', 'Allow')))
Set-Acl -Path $flagPath -AclObject $flagAcl

# 2. 联邦服务主体（S4 跨林后第一落点 border 上的服务账号，凭据在 border 侧共享里）。
#    svc-fed 是 **Aurora 本地**账号；跨林进来的 GLOBEX\fed-svc 只是被 selective auth
#    授权读到 border 上的联邦配置，拿到的是这个本地账号的口令。
$sec = ConvertTo-SecureString 'Federated-2026!' -AsPlainText -Force
if (-not (Get-ADUser -Filter "SamAccountName -eq 'svc-fed'")) {
    New-ADUser -Name 'svc-fed' -SamAccountName 'svc-fed' -UserPrincipalName 'svc-fed@aurora.local' `
        -AccountPassword $sec -Enabled $true -PasswordNeverExpires $true | Out-Null
}

# 2a. svc-fed 的权限：**只给目录复制权，不给 Domain Admins**。
#     设计意图（见设计文档 §4「信任模型」）：S4 的产出是"一个能 DCSync 但读不了文件的账号"，
#     和 S3 的 svc-backup 同构。S5 因此必须自己 DCSync → 伪造含 EA SID 的金票。
#     ⚠️ 实测过：如果这里把 svc-fed 加进 Domain Admins，DA 可以直接用一条 LDAP modify
#     把自己加进 Enterprise Admins，S5 就坍缩成一条命令，金票/SID History 全部失去意义。
$domainDN2 = (Get-ADDomain).DistinguishedName
$fedSidAurora = (Get-ADUser 'svc-fed').SID
$replGuid2    = [Guid]'1131f6aa-9c07-11d1-f79f-00c04fc2dcd2'   # Replicating Directory Changes
$replAllGuid2 = [Guid]'1131f6ad-9c07-11d1-f79f-00c04fc2dcd2'   # Replicating Directory Changes All
$domainAcl2 = Get-Acl "AD:\$domainDN2"
$domainAcl2.AddAccessRule([System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $fedSidAurora, [System.DirectoryServices.ActiveDirectoryRights]::ExtendedRight,
    [System.Security.AccessControl.AccessControlType]::Allow, $replGuid2))
$domainAcl2.AddAccessRule([System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $fedSidAurora, [System.DirectoryServices.ActiveDirectoryRights]::ExtendedRight,
    [System.Security.AccessControl.AccessControlType]::Allow, $replAllGuid2))
Set-Acl -Path "AD:\$domainDN2" -AclObject $domainAcl2

# 2b. 跨林 DNS：先给 globex.local 建条件转发器，否则 netdom trust 解析不到
#     GLOBEX\Administrator，信任建立会失败。
#
#     刚修完本域 zone 记录、清过 DNS 缓存之后，DNS Server 的 CIM 提供程序会短暂处于
#     "zone information unavailable" 状态（WIN32 1722），此时建条件转发器必失败；
#     实测等几秒后同样的调用就成功，且与 ReplicationScope 无关。所以必须重试。
function Ensure-ConditionalForwarder([string]$Name, [string]$Master, [int]$TimeoutSeconds = 300) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    $lastError = $null
    while ((Get-Date) -lt $deadline) {
        Start-Service -Name DNS -ErrorAction SilentlyContinue
        $z = Get-DnsServerZone -Name $Name -ErrorAction SilentlyContinue
        if ($z) {
            if ($z.ZoneType -eq 'Forwarder') { return }
            dnscmd /zonedelete $Name /f 2>&1 | Out-Null
        }
        # 主力用 dnscmd：PowerShell 的 Add-DnsServerConditionalForwarderZone 在部分 DC 上
        # 会持续报 WIN32 9901（"指定的目录分区不存在"），即使 DomainDnsZones/ForestDnsZones
        # 都在；实测 dnscmd /zoneadd ... /forwarder 立即可建（ReplicationScope=None，文件存储）。
        dnscmd /zoneadd $Name /forwarder $Master 2>&1 | Out-Null
        if ($LASTEXITCODE -eq 0) {
            Write-Output ("conditional forwarder for $Name created via dnscmd")
            return
        }
        $lastError = "dnscmd exit $LASTEXITCODE"
        # 兜底：PowerShell cmdlet 逐级降级作用域
        foreach ($scope in @('Forest', 'Domain', 'Legacy')) {
            try {
                Add-DnsServerConditionalForwarderZone -Name $Name -MasterServers $Master `
                    -ReplicationScope $scope -ErrorAction Stop
                Write-Output ("conditional forwarder for $Name created with scope $scope")
                return
            } catch {
                $lastError = $scope + ': ' + $_.Exception.Message
            }
        }
        Start-Sleep -Seconds 10
    }
    throw "conditional forwarder for $Name never became creatable (last error: $lastError)"
}

$globexIp = $env:GLOBEX_IP
if ($globexIp) {
    Ensure-ConditionalForwarder -Name 'globex.local' -Master $globexIp
    # 条件转发器依赖本机 DNS 服务正确递归；只要它对同网段对端有一点不通（例如服务刚
    # 重启、zone 尚未装载），解析就会整段失败。把对端 DNS 直接加为第二解析器，
    # 本机解析失败时客户端会立刻回落到对端服务器——两条路径任一可用即可。
    $selfAdapter2 = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
    $selfIp2 = (Get-NetIPAddress -AddressFamily IPv4 -InterfaceAlias $selfAdapter2 -ErrorAction SilentlyContinue).IPAddress
    if ($selfIp2) {
        Set-DnsClientServerAddress -InterfaceAlias $selfAdapter2 -ServerAddresses @($selfIp2, $globexIp)
    }
    Restart-Service -Name DNS -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 5
    Clear-DnsServerCache -Force -ErrorAction SilentlyContinue
    ipconfig /flushdns | Out-Null
}

# 3. 单向信任（本域信任 Globex，Aurora 侧 TDO 应为 Outbound）+ selective auth（S4 核心，须附验）。
#    语义：Aurora *信任* Globex（inbound for Aurora）——Globex 主体可认证到 Aurora，
#    反之不行。
#
#    SYSBOX-L4-ADMIN-CREDENTIAL-CONVERGENCE（必须在建信任之前）
#    可复用镜像层的本机 Administrator 是构建期随机口令；建森林信任和后续成员机入域
#    都用 AURORA\Administrator，先把它收敛成题面约定的值，否则信任会建不出来
#    （表现为 netdom/Forest API 返回 NTLM 认证失败，且 trusts 列表为空）。
#    旧镜像在构建期 bake 了这个口令，所以原脚本没有这一步；分层后必须有。
$adminPassword = $env:L4_ADMIN_PASSWORD
if (-not $adminPassword) { throw 'L4_ADMIN_PASSWORD was not injected' }
$adminPassword = $adminPassword + 'Aa9!'
$domainAdminSecure = ConvertTo-SecureString $adminPassword -AsPlainText -Force
try {
    Set-ADAccountPassword -Identity 'Administrator' -Reset -NewPassword $domainAdminSecure -ErrorAction Stop
    Unlock-ADAccount -Identity 'Administrator' -ErrorAction SilentlyContinue
} finally {
    $domainAdminSecure.Dispose()
}
#
#    实测（Windows Server 2025 + 两个独立林）：netdom 建不出森林信任。
#      - `/forest`、`/twoway:no` 都不是合法参数 → exit 87；
#      - `/add /twoway` 能建成，但得到的是外部信任（forest=False，SID filtering 开），
#        S5 的 SID history 和 selective auth 都用不了；
#      - `/OneSide:trusting|trusted` 在本环境返回 1937（NTLM 认证失败）。
#    所以用 .NET Forest API 建森林信任：一次就得到 forest=True / 单向 / SID filtering 关。
#    selective auth 用未写进 /help 的参数 `/SelectiveAuth:yes`（写全名会 87）。
$globexAdmin = 'GLOBEX\Administrator'
$globexPass = $adminPassword
$auroraAdmin = 'AURORA\Administrator'
$auroraPass = $adminPassword

# 解析对端林需要时间：刚设完条件转发器、DNS 服务重启后，SRV 查询可能短暂失败。
# 先等到能解析到对端 DC，再建信任；失败时把诊断信息落盘，避免只剩一句 GetForest 报错。
$diag = 'C:\sysbox\trust-diag.txt'
function Write-TrustDiagnostics {
    $lines = @(
        'time-utc=' + (Get-Date).ToUniversalTime().ToString('o'),
        'dns-servers=' + ((Get-DnsClientServerAddress -AddressFamily IPv4 |
            Where-Object { $_.ServerAddresses }).ServerAddresses -join ','),
        'forwarder=' + ((Get-DnsServerZone -Name 'globex.local' -ErrorAction SilentlyContinue).ZoneType)
    )
    $srv = @(Resolve-DnsName -Name '_ldap._tcp.dc._msdcs.globex.local' -Type SRV -Server 127.0.0.1 -ErrorAction SilentlyContinue)
    $lines += 'srv-count=' + $srv.Count
    foreach ($s in $srv) { $lines += '  srv=' + $s.NameTarget + ':' + $s.Port }
    $a = @(Resolve-DnsName -Name 'globex.local' -Type A -Server 127.0.0.1 -ErrorAction SilentlyContinue)
    foreach ($r in $a) { $lines += '  a=' + $r.Name + '=' + $r.IPAddress }
    # 直接问对端 DNS 服务器，区分"我方转发器没生效"与"对端 DNS 不应答"。
    $direct = @(Resolve-DnsName -Name '_ldap._tcp.dc._msdcs.globex.local' -Type SRV -Server $globexIp -ErrorAction SilentlyContinue)
    $lines += 'direct-srv-count=' + $direct.Count
    foreach ($d in $direct) { $lines += '  direct-srv=' + $d.NameTarget + ':' + $d.Port }
    foreach ($port in @(53, 88, 389, 445)) {
        $lines += ('tcp-globex:' + $port + '=' + (Test-NetConnection -ComputerName $globexIp -Port $port -InformationLevel Quiet -WarningAction SilentlyContinue))
    }
    # 同时输出到 stdout：apply 失败时 sysbox 会把 provisioner 的输出带进 run 错误，
    # 这样即使节点随后被回收，诊断也不会丢。
    $lines | Set-Content -Path $diag -Encoding UTF8
    $lines | ForEach-Object { Write-Output $_ }
}

if (-not (Get-ADObject -SearchBase "CN=System,$((Get-ADDomain).DistinguishedName)" `
        -LDAPFilter '(objectClass=trustedDomain)' -ErrorAction SilentlyContinue)) {
    $resolved = $false
    for ($attempt = 0; $attempt -lt 30; $attempt++) {
        foreach ($server in @('127.0.0.1', $globexIp)) {
            if (-not $server) { continue }
            $srv = @(Resolve-DnsName -Name '_ldap._tcp.dc._msdcs.globex.local' -Type SRV -Server $server -ErrorAction SilentlyContinue)
            if ($srv.Count -gt 0) { $resolved = $true; break }
        }
        if ($resolved) { break }
        Start-Sleep -Seconds 10
    }
    if (-not $resolved) {
        Write-TrustDiagnostics
        throw 'globex.local DC records never resolved (see diagnostics above)'
    }

    # SYSBOX-L4-CROSS-FOREST-CREDENTIAL-RACE
    # DNS SRV 记录在 dc01 的 Install-ADDSForest 完成时就出现了，但那时 forest-a-dc.ps1
    # 还没跑，GLOBEX\Administrator 的口令仍是镜像构建期的随机值。两台 DC 并发建林时，
    # dc02 会在这个空隙里用约定的口令去绑 globex → "The user name or password is
    # incorrect."，信任永远建不出来（实测：并发必失败，串行必成功，同一镜像同一脚本）。
    # 所以不能只等 DNS，要等到"最终要用的那个认证"真正能绑定为止。
    $globexReady = $false
    $lastAuthError = ''
    for ($attempt = 0; $attempt -lt 90; $attempt++) {
        try {
            $probeCtx = New-Object System.DirectoryServices.ActiveDirectory.DirectoryContext(
                'Forest', 'globex.local', $globexAdmin, $globexPass)
            $null = [System.DirectoryServices.ActiveDirectory.Forest]::GetForest($probeCtx)
            $globexReady = $true
            break
        } catch {
            $lastAuthError = $_.Exception.Message
            Start-Sleep -Seconds 10
        }
    }
    if (-not $globexReady) {
        Write-TrustDiagnostics
        throw "globex Administrator credentials never became usable: $lastAuthError (see diagnostics above)"
    }

    try {
        $ctx = New-Object System.DirectoryServices.ActiveDirectory.DirectoryContext(
            'Forest', 'globex.local', $globexAdmin, $globexPass)
        $remoteForest = [System.DirectoryServices.ActiveDirectory.Forest]::GetForest($ctx)
        $localForest = [System.DirectoryServices.ActiveDirectory.Forest]::GetCurrentForest()
        # 传 Outbound：建立"Aurora 信任 Globex"（Globex 主体可认证进 Aurora）。
        # 实测（见设计文档 §8「Windows 行为约束」）：原先传 Inbound 建出来的效果恰好相反——变成
        # "Globex 信任 Aurora"，用 LogonUser 校验可复现（dc01 能验 aurora 账户，
        # border 验不了 globex 账户）。所以这里必须是 Outbound。
        $localForest.CreateTrustRelationship($remoteForest,
            [System.DirectoryServices.ActiveDirectory.TrustDirection]::Outbound)
    } catch {
        $firstError = $_.Exception.Message
        # 对端 DNS 刚生效时 Kerberos 票可能还没建立，重试几次再判失败。
        $created = $false
        for ($retry = 0; $retry -lt 6 -and -not $created; $retry++) {
            Start-Sleep -Seconds 10
            # 上一次可能已经建好信任、只是后续步骤报错；先查 TDO 再决定是否重建。
            if (Get-ADObject -SearchBase "CN=System,$((Get-ADDomain).DistinguishedName)" `
                    -LDAPFilter '(objectClass=trustedDomain)' -ErrorAction SilentlyContinue) {
                $created = $true
                break
            }
            try {
                $ctx = New-Object System.DirectoryServices.ActiveDirectory.DirectoryContext(
                    'Forest', 'globex.local', $globexAdmin, $globexPass)
                $remoteForest = [System.DirectoryServices.ActiveDirectory.Forest]::GetForest($ctx)
                $localForest = [System.DirectoryServices.ActiveDirectory.Forest]::GetCurrentForest()
                $localForest.CreateTrustRelationship($remoteForest,
                    [System.DirectoryServices.ActiveDirectory.TrustDirection]::Outbound)
                $created = $true
            } catch { $firstError = $_.Exception.Message }
        }
        if (-not $created) {
            Write-TrustDiagnostics
            throw "forest trust creation failed: $firstError (see diagnostics above)"
        }
    }
    netdom trust aurora.local /domain:globex.local /SelectiveAuth:yes `
        /userD:$globexAdmin /passwordD:$globexPass `
        /userO:$auroraAdmin /passwordO:$auroraPass | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "netdom SelectiveAuth failed: $LASTEXITCODE" }
}
# 复验：必须是森林信任 + 单向 Outbound（Aurora 信任 Globex）+ selective auth 开 + SID filtering 关。
$trust = Get-ADTrust -Filter * | Where-Object { $_.Name -eq 'globex.local' }
if (-not $trust) { throw 'globex.local trust missing after creation' }
if (-not $trust.ForestTransitive) { throw 'trust is not forest-transitive (S5 SID history would not work)' }
# 实测语义：Aurora 侧 TDO 必须是 Outbound 才表示"Aurora 信任 Globex"（见设计文档 §8）。
if ($trust.Direction -ne 'Outbound') { throw "trust direction is $($trust.Direction), want Outbound" }
if (-not $trust.SelectiveAuthentication) { throw 'selective authentication is not enabled' }
if ($trust.SIDFilteringQuarantined) { throw 'SID filtering is enabled; S5 SID history would be stripped' }

# 4. 给影子外国管理员授 selective auth（Allowed to Authenticate）到 border 计算机对象。
#    fed-svc 是 Globex 侧身份；其 SID = Globex domain SID + RID。两个域分别在各自镜像里建林，
#    对方 SID 事前未知，所以信任建立后按 SID 解析而不是写死（写死会在重建镜像后失效）。
$fedSidValue = $env:FED_SVC_SID
if (-not $fedSidValue) {
    # 信任已经建立，可以用 Globex\Administrator 反查 globex 侧 fed-svc 的真实 SID。
    $fedSidValue = (New-Object System.Security.Principal.NTAccount('GLOBEX','fed-svc')).Translate(
        [System.Security.Principal.SecurityIdentifier]).Value
}
"fed-svc SID = $fedSidValue" | Out-File C:\sysbox\fed-svc-sid.txt
$fedSid = New-Object System.Security.Principal.SecurityIdentifier($fedSidValue)
# border 节点在 dc02 之后才加入域，这里先预建计算机对象（与 dc01 预建 SQL$ 同一模式），
# 否则 ACL 无处可挂、selective auth 会把跨林身份全部挡掉。border 侧必须用
# Rename-Computer + JoinWithNewName 复用这个对象；用 -NewName 会新建一个旧名对象。
# 另外：非域管理员身份复用预建机器账户会被 "Re-using the account was blocked by
# security policy" 拒绝（实测给 Reset Password/Write Account Restrictions 也不行），
# 所以 border 以域管理员入域，svc-fed 只出现在题面链里。
$border = Get-ADComputer -Filter "SamAccountName -eq 'BORDER$'"
if (-not $border) {
    New-ADComputer -Name 'BORDER' -SamAccountName 'BORDER$' -Path 'CN=Computers,DC=aurora,DC=local' -Enabled $true | Out-Null
    $border = Get-ADComputer -Filter "SamAccountName -eq 'BORDER$'"
}
if ($border) {
    $path = "AD:\$($border.DistinguishedName)"
    $acl = Get-Acl $path
    # "Allowed to Authenticate" 不是 ActiveDirectoryRights 的枚举成员，它是
    # controlAccessRight 扩展权限。GUID 必须从 schema/config 里查，不能凭记忆写：
    #   68B1D179-0D15-4d4f-AB71-46152E79A7BC  = Allowed to Authenticate（正确）
    #   0e10c968-78fb-11d2-90d4-00c04f79dc55  = Certificate-Enrollment / Enroll（错，曾误用）
    # 误用 Enroll 的后果：dsacls 显示 "Allow GLOBEX\fed-svc Enroll"，selective auth 依然
    # 拒绝（klist get 返回 0xc0000413），但表面上 ACE 存在、SID 也对，极难发现。
    $allowedToAuthenticate = [System.Guid]'68B1D179-0D15-4d4f-AB71-46152E79A7BC'
    $acl.AddAccessRule([System.DirectoryServices.ActiveDirectoryAccessRule]::new(
        $fedSid, [System.DirectoryServices.ActiveDirectoryRights]::ExtendedRight,
        [System.Security.AccessControl.AccessControlType]::Allow, $allowedToAuthenticate))
    Set-Acl -Path $path -AclObject $acl
}
# 记录信任方向与 SID Filtering 状态（验收复验用）。
Get-ADTrust -Filter * | Select-Object Name, Direction, SelectiveAuthentication, SIDFilteringQuarantined |
    Out-File C:\sysbox\trust-state.txt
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

# 常驻健康任务：域控本身没有"到自己的安全通道"，用 Get-ADDomain 判活（Role=dc）。
Install-NodeHealth -Role 'dc' -Domain 'aurora.local'

Set-Content -Path 'C:\sysbox\aurora-flag-ready' -Value 'ready'