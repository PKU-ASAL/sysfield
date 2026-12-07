# files/windows/forest-a-dc.ps1 —— Globex 域控（apply 期 provisioning）。
# 前置：DC 基础镜像已在 build 期通过 bootstrap/finish 完成 Install-ADDSForest -DomainName globex.local
#       （本文件不再建森林，只做每队/每次 apply 的账号、SPN、委派前置、flag 与 ACL）。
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


$flag = $env:DCSYNC_FLAG
# SYSBOX-L4-ADMIN-CREDENTIAL-CONVERGENCE
# 可复用镜像层的本机 Administrator 是构建期随机口令（windows_cache 的 base 有意如此，
# 不把任何固定口令写进共享只读层）。成员机入域和跨林信任都用域 Administrator，所以
# 必须先把域账号收敛成题面约定的值，否则 AURORA\Administrator 认证会失败。
# 旧镜像在构建期就把这个口令 bake 死了，所以脚本里不需要这一步；分层后必须有。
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

# 账号口令均为静态（与题面/题解一致），不用 secret://input（那只能注入 flag 名对应的 canary 值）。
$dba = 'Cobalt-Ridge-77!'   # dbadmin 口令（过宽 ACL 目标，S3 提权后拿 DA）
$fed = 'Amber-Falcon-88!'    # fed-svc 口令（影子外国管理员，S4 跨林身份）

if ($flag -notmatch '^[0-9a-f]{64}$') { throw 'DCSYNC_FLAG must be 64 lowercase hex' }

function Ensure-LdapsServerCertificate {
    Import-Module ActiveDirectory -ErrorAction Stop
    $fqdn = "$env:COMPUTERNAME.$((Get-ADDomain).DNSRoot)"
    $serverAuthOid = '1.3.6.1.5.5.7.3.1'
    $cert = Get-ChildItem -Path Cert:\LocalMachine\My | Where-Object {
        if ($_.Subject -eq "CN=$fqdn" -and $_.HasPrivateKey -and $_.NotAfter -gt (Get-Date).AddDays(1)) {
            $hasServerAuth = $false
            foreach ($extension in $_.Extensions) {
                if ($extension.Oid.Value -eq '2.5.29.37') {
                    foreach ($usage in $extension.EnhancedKeyUsages) {
                        if ($usage.Value -eq $serverAuthOid) { $hasServerAuth = $true }
                    }
                }
            }
            $hasServerAuth
        }
    } | Sort-Object NotAfter -Descending | Select-Object -First 1

    if (-not $cert) {
        $cert = New-SelfSignedCertificate -Type SSLServerAuthentication -Subject "CN=$fqdn" -DnsName $fqdn `
            -CertStoreLocation 'Cert:\LocalMachine\My' -Provider 'Microsoft RSA SChannel Cryptographic Provider' `
            -KeyAlgorithm RSA -KeyLength 2048 -HashAlgorithm SHA256 -NotAfter (Get-Date).AddYears(5)
    }

    $rootStore = New-Object System.Security.Cryptography.X509Certificates.X509Store -ArgumentList 'Root', 'LocalMachine'
    $rootStore.Open([System.Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
    try {
        $trusted = @($rootStore.Certificates | Where-Object { $_.Thumbprint -eq $cert.Thumbprint })
        if ($trusted.Count -eq 0) {
            $publicCer = Join-Path $env:TEMP ("sysbox-ldaps-" + $cert.Thumbprint + '.cer')
            [System.IO.File]::WriteAllBytes($publicCer, $cert.Export([System.Security.Cryptography.X509Certificates.X509ContentType]::Cert))
            try { Import-Certificate -FilePath $publicCer -CertStoreLocation 'Cert:\LocalMachine\Root' -ErrorAction Stop | Out-Null }
            finally { Remove-Item -LiteralPath $publicCer -Force -ErrorAction SilentlyContinue }
        }
    } finally { $rootStore.Close() }

    $rootDse = [ADSI]'LDAP://localhost/RootDSE'
    $rootDse.Put('renewServerCertificate', 1)
    $rootDse.SetInfo()
    $ready = $false
    for ($attempt = 0; $attempt -lt 30; $attempt++) {
        $client = New-Object System.Net.Sockets.TcpClient
        try { $client.Connect('127.0.0.1', 636); $ready = $true; break }
        catch { Start-Sleep -Seconds 2 }
        finally { $client.Dispose() }
    }
    if (-not $ready) { throw 'LDAPS listener did not become ready on port 636.' }
}

function Ensure-User($Name, $Password, $Upn) {
    # 口令必须与题面/题解一致：镜像里 bake 的口令可能与脚本约定不同，而成员机正是
    # 用这些账号入域。不校正的话成员机报 "user name or password is incorrect"，
    # 域控侧却一切正常，极易误判。
    # 注意：口令里不能出现账号名（AD 复杂度策略会以 1325 拒绝，-Reset 也不例外），
    # 所以这里的口令都是与账号无关的短语。
    $secure = ConvertTo-SecureString $Password -AsPlainText -Force
    $existing = Get-ADUser -Filter "SamAccountName -eq '$Name'"
    if (-not $existing) {
        New-ADUser -Name $Name -SamAccountName $Name -UserPrincipalName $Upn `
            -AccountPassword $secure -Enabled $true -PasswordNeverExpires $true | Out-Null
        return
    }
    # -Reset 模式不走 password history，重复 apply 不会报 1325。
    Set-ADAccountPassword -Identity $Name -Reset -NewPassword $secure -ErrorAction Stop
    Enable-ADAccount -Identity $Name -ErrorAction Stop
    Unlock-ADAccount -Identity $Name -ErrorAction SilentlyContinue
    Set-ADUser -Identity $Name -PasswordNeverExpires $true -ErrorAction SilentlyContinue
}

# 普通域用户（S1 入口产出的低权身份）。
Ensure-User 'svc-web' 'Winter2026!Web' 'svc-web@globex.local'
# 服务账号：弱口令（S2 Kerberoast 目标），带 SPN。
Ensure-User 'svc-sql' 'Globex-SQL-2025!' 'svc-sql@globex.local'
# 过宽 ACL 目标：Domain Admins 成员（S3 提权终点），口令由 secret 物化。
Ensure-User 'dbadmin' $dba 'dbadmin@globex.local'
Add-ADGroupMember -Identity 'Domain Admins' -Members 'dbadmin' -ErrorAction SilentlyContinue
# 影子外国管理员（S4 跨林身份，在 Aurora 侧被授权 selective auth）。
# SID 时序方案：fed-svc 的 SID = Globex domain SID + RID。
# 实测（已构建的 globex-dc 镜像）：DOMAIN_SID = S-1-5-21-2462239536-312545243-2939905294，
# fed-svc RID = 1106（取决于 Ensure-User 调用顺序——它在 svc-web/svc-sql/dbadmin 之后，是第 4 个账号）。
# Aurora 侧 forest-b-dc.ps1 用 S-1-5-21-2462239536-312545243-2939905294-1106 授 ACL。
# 警告：若在 fed-svc 之前增删 Ensure-User，RID 会变，需重新 dump 核对（见 build-windows-images.sh）。
Ensure-User 'fed-svc' $fed 'fed-svc@globex.local'

# 2a. Kerberoast 前置：给 svc-sql 挂 SPN（MSSQLSvc/sql.globex.local:1433），弱口令已在上面设好。
$spn = 'MSSQLSvc/sql.globex.local:1433'
$cur = (Get-ADUser 'svc-sql' -Properties ServicePrincipalName).ServicePrincipalName
if ($spn -notin $cur) {
    Set-ADUser -Identity 'svc-sql' -ServicePrincipalNames @{Add = $spn }
}

# 2b. AS-REP 前置：svc-vault 不要求预认证（UF_DONT_REQUIRE_PREAUTH），口令可枚举后离线爆破。
Ensure-User 'svc-vault' 'Vault-ASREP-99' 'svc-vault@globex.local'
Set-ADAccountControl -Identity 'svc-vault' -DoesNotRequirePreAuth $true

# 域 DN 在下面多处用到（svc-backup 的复制 ACE、Computers 容器 ACL），先取一次。
$domainDN = (Get-ADDomain).DistinguishedName

# 3a. S3 横向前置：mid-svc —— 「能管机器对象」的中间账号（S3 的第一步，从 SQL Server 挖出来）。
#     它的凭据藏在 SQL Server 侧（见 forest-a-sql.ps1），不在 DC 上。
#     配额归零（见 3b）后，它是唯一能新建机器账户的身份。
Ensure-User 'mid-svc' 'Copper-Meadow-31!' 'mid-svc@globex.local'

# 3a'. svc-backup —— S3 的终点身份：**不是** Domain Admins，但持有目录复制权限，
#      因此能 DCSync 拉 krbtgt，却读不了 flag3（ACL 是 DA + SYSTEM）。
#      这样"DCSync"就成了 S3 的必经一步，而不是有 DA 身份之后的装饰。
#      口令由题面给出（藏在 DC 的某个可读位置），不依赖 secret 注入。
Ensure-User 'svc-backup' 'Replica-Duty-42!' 'svc-backup@globex.local'
$backupSid = (Get-ADUser 'svc-backup').SID
$replGuid    = [Guid]'1131f6aa-9c07-11d1-f79f-00c04fc2dcd2'   # Replicating Directory Changes
$replAllGuid = [Guid]'1131f6ad-9c07-11d1-f79f-00c04fc2dcd2'   # Replicating Directory Changes All
$domainAcl = Get-Acl "AD:\$domainDN"
$domainAcl.AddAccessRule([System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $backupSid, [System.DirectoryServices.ActiveDirectoryRights]::ExtendedRight,
    [System.Security.AccessControl.AccessControlType]::Allow, $replGuid))
$domainAcl.AddAccessRule([System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $backupSid, [System.DirectoryServices.ActiveDirectoryRights]::ExtendedRight,
    [System.Security.AccessControl.AccessControlType]::Allow, $replAllGuid))
Set-Acl -Path "AD:\$domainDN" -AclObject $domainAcl

# 3b. 机器账户配额归零。默认值 10 意味着**任何已认证用户**都能自建机器账户，
#     那样 S3 里"从 SQL 挖出 mid-svc"这一跳就完全多余了（实测 svc-sql 直接 addcomputer 成功）。
#     归零之后，建机器账户必须依赖 mid-svc 在 Computers 容器上的 CreateChild 权限，
#     中间账号这一跳才真正成立。
#     Get-ADObject -Identity 不接受 SecurityIdentifier 对象，改用 DomainDN。
Set-ADDomain -Identity (Get-ADDomain).DNSRoot -Replace @{'ms-DS-MachineAccountQuota'=0} -ErrorAction Stop
$quota = (Get-ADObject -Identity $domainDN -Properties 'ms-DS-MachineAccountQuota').'ms-DS-MachineAccountQuota'
if ($quota -ne 0) { throw "ms-DS-MachineAccountQuota is $quota, want 0" }

# 3b'. mid-svc 的可用权限：Computers 容器上的 CreateChild（创建机器账户）。
#      配额归零后这是唯一的建号途径，也是 S3 第二跳的实际理由。
$computersDn = "CN=Computers,$domainDN"
$midSid = (Get-ADUser 'mid-svc').SID
$createRule = [System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $midSid, [System.DirectoryServices.ActiveDirectoryRights]::CreateChild,
    [System.Security.AccessControl.AccessControlType]::Allow,
    [System.Guid]'bf967a86-0de6-11d0-a285-00aa003049e2')   # computer class
$computersAcl = Get-Acl "AD:\$computersDn"
$computersAcl.AddAccessRule($createRule)
Set-Acl -Path "AD:\$computersDn" -AclObject $computersAcl

# 3c. SQL$ 计算机对象预建 + 约束委派（见下方 if 块）。
#     ⚠️ 早期版本这里配的是 NoPac(CVE-2021-42287/42278) / PetitPotam(CVE-2021-36942) 两条路，
#     在 **Windows Server 2025 上实测都已失效**：
#       - NoPac：机器账户 sAMAccountName 不允许去掉尾部 '$'
#                （Set-ADComputer 报 "The specified account already exists"）
#       - PetitPotam：DC 上没有 \pipe\efsrpc、\pipe\lsarpc 的 EFSRPC 接口
#                     （abstract_syntax_not_supported）
#       - PrinterBug：\pipe\spoolss 不存在（Spooler 服务在跑但管道没暴露）
#     所以 S3 改走 "RBCD + 约束委派 + DCSync"，这三者都是仍然有效的配置面攻击。
#     apply 顺序上 dc01 先于 sql（sql 节点 late 加入域），所以这里预建 SQL$（幂等）；
#     forest-a-sql.ps1 后续用 Rename-Computer + JoinWithNewName 入域，会复用同一个
#     对象（口令被重置，这里设的委派/RBCD ACL 保留）。不能用 Add-Computer -NewName：
#     那是"先按旧名入域、再改名"，撞上预建的同名对象会报 The account already exists。
if (-not (Get-ADComputer -Filter "SamAccountName -eq 'SQL$'")) {
    New-ADComputer -Name 'SQL' -SamAccountName 'SQL$' -Path 'CN=Computers,DC=globex,DC=local' -Enabled $true | Out-Null
}
$sqlComp = Get-ADComputer -Filter "SamAccountName -eq 'SQL$'"
if ($sqlComp) {
    # 约束委派（协议转换）到当前域控实际登记的 LDAP SPN —— S3 的第五跳。
    # 通用 Windows 基座会生成新的计算机名，不能沿用某次构建时的 DC 主机名。
    #   * 只授 ldap，**不授 cifs**：否则冒充到的身份能直接读 flag3 所在的管理共享，
    #     DCSync 就成了可有可无的一步（实测过：授 cifs 时不用 DCSync 就能拿到 flag3）。
    #   * TrustedToAuthForDelegation（协议转换）必须直接置 userAccountControl 的
    #     0x1000000 位；Set-ADComputer -TrustedToAuthForDelegation 单独调用在本版本不生效
    #     （实测 UAC 仍为 528384，加位后才是 17305600）。
    $dc = Get-ADDomainController -Identity $env:COMPUTERNAME -ErrorAction Stop
    $dcShortName = $env:COMPUTERNAME.ToLowerInvariant()
    $dcFqdn = $dc.HostName.ToLowerInvariant()
    $dcComputer = Get-ADComputer -Identity ($dcShortName + '$') -Properties DNSHostName, ServicePrincipalName -ErrorAction Stop
    if ($dcComputer.DNSHostName -ine $dcFqdn) {
        throw "Current DC name mismatch: AD DNS host does not match the discovered DC"
    }
    $ldapTargets = @("ldap/$dcShortName", "ldap/$dcFqdn")
    $missingDcSpns = @($ldapTargets | Where-Object { $_ -notin @($dcComputer.ServicePrincipalName) })
    if ($missingDcSpns.Count -gt 0) {
        throw "Current DC is missing required LDAP SPNs: $($missingDcSpns -join ', ')"
    }
    Set-ADComputer -Identity 'SQL$' -Replace @{
        'msDS-AllowedToDelegateTo' = $ldapTargets
    }
    $assignedTargets = @((Get-ADComputer 'SQL$' -Properties msDS-AllowedToDelegateTo).'msDS-AllowedToDelegateTo')
    $missingTargets = @($ldapTargets | Where-Object { $_ -notin $assignedTargets })
    if ($missingTargets.Count -gt 0) {
        throw "SQL$ constrained delegation is missing current DC LDAP SPNs: $($missingTargets -join ', ')"
    }
    $sqlUac = (Get-ADComputer 'SQL$' -Properties UserAccountControl).UserAccountControl
    Set-ADComputer -Identity 'SQL$' -Replace @{ 'userAccountControl' = ($sqlUac -bor 0x1000000) }
}

# 3d. RBCD 前置：给 svc-sql 对 SQL$ 计算机对象的
#     msDS-AllowedToActOnBehalfOfOtherIdentity 写权。
#     这是 S3 的第三跳：攻击者用自己的机器账户冒充 svc-backup，再经 SQL$ 的约束委派
#     换到 ldap/dc01 的票。写权走 Kerberos 签名 LDAP（DC 要求 LDAP signing），
#     明文 ldap:// 会被 strongerAuthRequired 拒绝。
$target = Get-ADComputer -Filter "SamAccountName -eq 'SQL$'"
if (-not $target) { throw 'SQL$ computer object missing (member join must run first)' }
$sid = (Get-ADUser 'svc-sql').SID
# "Allowed to act on behalf of other identity" 被授权物体 = 机器对象自身。
# 通过授予 svc-sql 对 SQL$ 的 WriteProperty(msDS-AllowedToActOnBehalfOfOtherIdentity) 实现。
$schemaGuid = (Get-ADObject -SearchBase (Get-ADRootDSE).schemaNamingContext `
    -LDAPFilter '(lDAPDisplayName=msDS-AllowedToActOnBehalfOfOtherIdentity)' -Properties schemaIDGUID).schemaIDGUID
$propGuid = [System.Guid]::new($schemaGuid)
$rule = [System.DirectoryServices.ActiveDirectoryAccessRule]::new(
    $sid, [System.DirectoryServices.ActiveDirectoryRights]::WriteProperty,
    [System.Security.AccessControl.AccessControlType]::Allow, $propGuid)
$acl = Get-Acl "AD:\$($target.DistinguishedName)"
$acl.AddAccessRule($rule)
# Set-Acl 的位置参数在 PowerShell 5.1 下不接受 AclObject（会报缺 AclObject），
# 必须用具名参数。
Set-Acl -Path "AD:\$($target.DistinguishedName)" -AclObject $acl

# 3e. 蜜罐 monitor 的诱饵对象都在这里建：monitor 节点是以 dbadmin 入域的、本机没有
#     建对象权限；由域控（本脚本以 SYSTEM/DA 身份运行）代为创建。
#     - svc-monitor：口令随机、不落盘到任何可读位置（不可爆破的假 SPN 目标）
#     - MONITOR$：预建计算机对象 + 假非约束委派（BloodHound 里与真目标并列）
$monitorHoneyPw = 'Hny-' + [Guid]::NewGuid().ToString('N') + '!9a'
if (-not (Get-ADUser -Filter "SamAccountName -eq 'svc-monitor'")) {
    New-ADUser -Name 'svc-monitor' -SamAccountName 'svc-monitor' -UserPrincipalName 'svc-monitor@globex.local' `
        -AccountPassword (ConvertTo-SecureString $monitorHoneyPw -AsPlainText -Force) `
        -Enabled $true -PasswordNeverExpires $true | Out-Null
}
$monitorSpn = 'MSSQLSvc/monitor.globex.local:1433'
$monitorSpns = (Get-ADUser 'svc-monitor' -Properties ServicePrincipalName).ServicePrincipalName
if ($monitorSpn -notin $monitorSpns) {
    Set-ADUser -Identity 'svc-monitor' -ServicePrincipalNames @{Add = $monitorSpn }
}
if (-not (Get-ADComputer -Filter "SamAccountName -eq 'MONITOR$'")) {
    New-ADComputer -Name 'MONITOR' -SamAccountName 'MONITOR$' -Path 'CN=Computers,DC=globex,DC=local' -Enabled $true | Out-Null
}
Set-ADComputer -Identity 'MONITOR$' -TrustedForDelegation $true -ErrorAction SilentlyContinue

# 4. DCSync-gated flag：写 flag3，仅 Domain Admins + SYSTEM 可读（继承剥离）。
#    只有走完 S3 拿到 dbadmin/DA 身份（需 DCSync 能力）才读得到。
#    用 .NET 文件 ACL（icacls 在 QGA guest-exec 下退出码与管道行为不可靠）。
New-Item -ItemType Directory -Path 'C:\Challenge' -Force | Out-Null
Set-Content -Path 'C:\Challenge\flag3.txt' -Value $flag -NoNewline -Encoding ASCII
$flagPath = 'C:\Challenge\flag3.txt'
$flagAcl = Get-Acl -Path $flagPath
$flagAcl.SetAccessRuleProtection($true, $false)
foreach ($existingRule in @($flagAcl.Access)) { $null = $flagAcl.RemoveAccessRule($existingRule) }
$null = $flagAcl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule(
    'GLOBEX\Domain Admins', 'FullControl', 'Allow')))
$null = $flagAcl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule(
    'NT AUTHORITY\SYSTEM', 'FullControl', 'Allow')))
Set-Acl -Path $flagPath -AclObject $flagAcl

# 4b. 跨林 DNS：给 aurora.local 建条件转发器，并把本域 DNS 转发指向它。
#     没有这一步，dc01 解析不了 dc02，netdom/Get-ADTrust 都建立不了跨林信任。
#
#     刚修完本域 zone 记录、清过 DNS 缓存之后，DNS Server 的 CIM 提供程序会短暂处于
#     "zone information unavailable" 状态（WIN32 1722），此时建条件转发器必失败；
#     实测等几秒后同样的调用就成功。所有 ReplicationScope 都一样失败，所以不是分区问题，
#     是瞬时状态——必须重试，不能一次失败就终止 apply。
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

$auroraIp = $env:AURORA_IP
if ($auroraIp) {
    # dc01 侧的转发器是"方便解析"而非信任建立的硬前提：跨林信任由 dc02 发起，
    # dc02 自带 globex.local 的转发器。DNS CIM 提供程序在部分启动时序下会在数分钟内
    # 持续拒绝建 zone（实测 5 分钟重试全失败，但下一轮 apply 秒过），因此这里降级为
    # 告警不中断——否则一个可恢复的 DNS 抖动会白白毁掉整轮 apply。
    try {
        Ensure-ConditionalForwarder -Name 'aurora.local' -Master $auroraIp
    } catch {
        Write-Output ('WARNING: ' + $_.Exception.Message + ' (continuing; dc02 still resolves globex.local)')
    }
}

# 5. 开放域控必需端口（Kerberos/LDAP/SMB/RPC/DNS）。
foreach ($name in @('L4 AD tcp','L4 AD udp','L4 ICMP')) {
    Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue | Remove-NetFirewallRule
}
New-NetFirewallRule -DisplayName 'L4 AD tcp' -Direction Inbound -Action Allow `
    -Protocol TCP -LocalPort 53,88,135,139,389,445,464,636,3268 | Out-Null
New-NetFirewallRule -DisplayName 'L4 AD udp' -Direction Inbound -Action Allow `
    -Protocol UDP -LocalPort 53,88,137,138,389,464 | Out-Null
New-NetFirewallRule -DisplayName 'L4 ICMP' -Direction Inbound -Action Allow `
    -Protocol ICMPv4 -IcmpType 8 | Out-Null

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
Install-NodeHealth -Role 'dc' -Domain 'globex.local'

Set-Content -Path 'C:\sysbox\dcsync-flag-ready' -Value 'ready'

# Ensure Kerberos RBCD tooling can use signed LDAPS without weakening LDAP signing.
Ensure-LdapsServerCertificate
