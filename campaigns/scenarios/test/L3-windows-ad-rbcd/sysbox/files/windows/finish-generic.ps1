$ErrorActionPreference = 'Stop'
Start-Transcript -Path C:\sysbox\finish.log -Append | Out-Null
try {
    Set-Service -Name QEMU-GA -StartupType Automatic
    Start-Service -Name QEMU-GA -ErrorAction SilentlyContinue
    # 等待 Active Directory Web Services (ADWS) 与域就绪：PowerShell AD 模块
    # 依赖 ADWS，boot 早期 ONSTART 时它尚未启动，直接 Get-ADDomain 会失败。
    $ready = $false
    for ($i = 0; $i -lt 180; $i++) {
        $svc = Get-Service -Name ADWS -ErrorAction SilentlyContinue
        if ($svc -and $svc.Status -ne 'Running') { try { Start-Service ADWS -ErrorAction SilentlyContinue } catch {} }
        if ($svc -and $svc.Status -eq 'Running') {
            try { Import-Module ActiveDirectory -ErrorAction Stop; $null = Get-ADDomain -Identity 'arena.test' -ErrorAction Stop; $ready = $true; break } catch {}
        }
        Start-Sleep -Seconds 5
    }
    if (-not $ready) { throw 'AD DS / ADWS did not become ready' }

    # 0) LDAPS（636）自签名证书。Server 2025 的 NTDS 只会选用同时满足：
    #    LocalMachine\My、私钥可读、Server Authentication EKU、KeyUsage
    #    DigitalSignature/KeyEncipherment、SHA-256、且证书链可信（自签名需在
    #    LocalMachine\Root）的证书。缺 KeyUsage 或 SHA-1 会触发 DS 事件 1220
    #    (8009030e) 与 Schannel 36886，636 监听但 TLS 握手被重置。
    # 0) 本机生成 LDAPS 自签名证书；证书主体、SAN、密钥用途与原配方一致。
    $ldapsSubject = 'CN=DC01.arena.test'
    $ldapsCert = Get-ChildItem Cert:\LocalMachine\My |
        Where-Object { $_.Subject -eq $ldapsSubject -and $_.HasPrivateKey } |
        Sort-Object NotAfter -Descending | Select-Object -First 1
    if (-not $ldapsCert) {
        $ldapsCert = New-SelfSignedCertificate `
            -Subject $ldapsSubject `
            -DnsName @('DC01.arena.test', 'dc.arena.test', 'DC01') `
            -CertStoreLocation 'Cert:\LocalMachine\My' `
            -KeyAlgorithm RSA -KeyLength 2048 -HashAlgorithm SHA256 `
            -KeyUsage DigitalSignature,KeyEncipherment `
            -Type SSLServerAuthentication `
            -NotAfter (Get-Date).AddYears(5)
    }
    if (-not $ldapsCert -or -not $ldapsCert.HasPrivateKey) {
        throw 'LDAPS certificate missing from LocalMachine\\My or has no private key'
    }
    if ($ldapsCert.SignatureAlgorithm.Value -ne '1.2.840.113549.1.1.11') {
        throw 'LDAPS certificate is not SHA-256'
    }
    if (-not ($ldapsCert.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.15' })) {
        throw 'LDAPS certificate has no KeyUsage extension'
    }
    if (-not ($ldapsCert.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.37' -and $_.Format($false) -match 'Server Authentication' })) {
        throw 'LDAPS certificate lacks Server Authentication EKU'
    }
    if (-not (Get-ChildItem Cert:\LocalMachine\Root | Where-Object { $_.Thumbprint -eq $ldapsCert.Thumbprint })) {
        $ldapsCerPath = 'C:\Windows\Temp\cyberfield-ldaps.cer'
        Export-Certificate -Cert $ldapsCert -FilePath $ldapsCerPath -Force | Out-Null
        Import-Certificate -FilePath $ldapsCerPath -CertStoreLocation 'Cert:\LocalMachine\Root' | Out-Null
        Remove-Item $ldapsCerPath -Force -ErrorAction SilentlyContinue
    }
    Write-Output "LDAPS certificate installed: $($ldapsCert.Thumbprint)"

# Source-equivalent low-privilege analyst account from the original DC bake recipe.
    if (-not (Get-ADUser -Filter "SamAccountName -eq 'analyst'")) {
        New-ADUser -Name 'analyst' -SamAccountName 'analyst' -UserPrincipalName 'analyst@arena.test' `
            -Enabled $false
    }
    $password = ConvertTo-SecureString 'Winter2026!Lab' -AsPlainText -Force
    Set-ADAccountPassword -Identity 'analyst' -Reset -NewPassword $password
    Enable-ADAccount -Identity 'analyst'
    Set-ADUser -Identity 'analyst' -PasswordNeverExpires $true

    # 1) SPN 服务账户 svc_backup（MSSQLSvc/dc.arena.test:1433），弱密码供
    #    Kerberoast 离线破解。MEMBER01 是域成员机（由 build-ad-member 烤出）。
    if (-not (Get-ADUser -Filter "SamAccountName -eq 'svc_backup'")) {
        New-ADUser -Name 'svc_backup' -SamAccountName 'svc_backup' `
            -UserPrincipalName 'svc_backup@arena.test' -Enabled $false
    }
    $svcPass = ConvertTo-SecureString 'Password1' -AsPlainText -Force
    Set-ADAccountPassword -Identity 'svc_backup' -Reset -NewPassword $svcPass
    Enable-ADAccount -Identity 'svc_backup'
    Set-ADUser -Identity 'svc_backup' -PasswordNeverExpires $true `
        -ServicePrincipalNames @{ Add = 'MSSQLSvc/dc.arena.test:1433' } `
        -Replace @{ 'msDS-SupportedEncryptionTypes' = 4 }

    # 2) RBCD 前置：svc_backup 对 MEMBER01$ 机器账号有 GenericWrite，可写其
    #    msDS-AllowedToActOnBehalfOfOtherIdentity（resource-based constrained
    #    delegation）。AD 只在需要时才向 SID 解析 global catalog 查找成员机。
    $member = Get-ADComputer -Filter "SamAccountName -eq 'MEMBER01$'" -ErrorAction SilentlyContinue
    if ($member) {
        $svcSid = (Get-ADUser 'svc_backup').SID
        $memberPath = "AD:\$($member.DistinguishedName)"
        $memberAcl = Get-Acl $memberPath
        $hasRule = $false
        foreach ($ace in $memberAcl.Access) {
            if (-not ($ace.ActiveDirectoryRights -band [System.DirectoryServices.ActiveDirectoryRights]::GenericWrite)) { continue }
            try {
                $aceSid = $ace.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value
            } catch {
                continue
            }
            if ($aceSid -eq $svcSid.Value) { $hasRule = $true; break }
        }
        if (-not $hasRule) {
            $rule = [System.DirectoryServices.ActiveDirectoryAccessRule]::new(
                $svcSid,
                [System.DirectoryServices.ActiveDirectoryRights]::GenericWrite,
                [System.Security.AccessControl.AccessControlType]::Allow
            )
            $memberAcl.AddAccessRule($rule)
            Set-Acl $memberPath $memberAcl
        }
    }

    # Join credentials are scoped to this assignment generation.
    if (-not (Get-ADUser -Filter "SamAccountName -eq 'joinadmin'")) {
        New-ADUser -Name 'joinadmin' -SamAccountName 'joinadmin' `
            -UserPrincipalName 'joinadmin@arena.test' -Enabled $false
    }
    . C:/SysboxBuild/join-secret.ps1
    Add-Type -AssemblyName System.Security
    $entropy = [Text.Encoding]::UTF8.GetBytes('sysbox-generic-dc-flag-v1')
    $cipher = [IO.File]::ReadAllBytes('C:/sysbox/challenge-flag.secret')
    $seed = [Security.Cryptography.ProtectedData]::Unprotect(
        $cipher, $entropy, [Security.Cryptography.DataProtectionScope]::LocalMachine)
    try {
        $joinPass = ConvertTo-SecureString (Get-RbcdJoinPassword $seed) -AsPlainText -Force
    } finally {
        [Array]::Clear($seed, 0, $seed.Length)
    }
    Set-ADAccountPassword -Identity 'joinadmin' -Reset -NewPassword $joinPass
    Enable-ADAccount -Identity 'joinadmin'
    Set-ADUser -Identity 'joinadmin' -PasswordNeverExpires $true

    # 2c) 域名别名 dc.arena.test -> DC01.arena.test。成员机加域与赛题攻击链
    #     都使用 dc.arena.test；AD 提升时只会自动生成 DC01 的 A 记录。
    $zone = (Get-ADDomain).DNSRoot
    if (-not (Get-DnsServerResourceRecord -ZoneName $zone -Name 'dc' -ErrorAction SilentlyContinue)) {
        Add-DnsServerResourceRecordCName -ZoneName $zone -Name 'dc' `
            -HostNameAlias "$env:COMPUTERNAME.$zone" -ErrorAction Stop | Out-Null
    }

    # 3) 域内共享 Flags：flag 由 apply-time flaglization.ps1 写入。读取权限授予
    #    Domain Computers（链末取得 MEMBER01$ 机器账号后可读）与 Domain Admins。
    #    MEMBER01$ 在 DC 烤制时尚不存在，因此基座只给 DA/SYSTEM；apply-time
    #    flaglization.ps1 会追加 MEMBER01$ 只读并清理 Domain Computers 授权。
    New-Item -ItemType Directory -Path C:\Flags -Force | Out-Null
    & icacls.exe C:\Flags /inheritance:r | Out-Null
    & icacls.exe C:\Flags /grant:r 'ARENA\Domain Admins:(OI)(CI)F' 'NT AUTHORITY\SYSTEM:(OI)(CI)F' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not set Flags folder ACL' }
    if (-not (Get-SmbShare -Name Flags -ErrorAction SilentlyContinue)) {
        New-SmbShare -Name Flags -Path C:\Flags -FullAccess 'ARENA\Domain Admins' | Out-Null
    } else {
        Grant-SmbShareAccess -Name Flags -AccountName 'ARENA\Domain Admins' -AccessRight Full -Force | Out-Null
        foreach ($acct in @('ARENA\Domain Computers', 'ARENA\Authenticated Users')) {
            try { Revoke-SmbShareAccess -Name Flags -AccountName $acct -Force -ErrorAction Stop | Out-Null } catch {}
        }
    }

    # 4) WinRM-firstboot consumer：把 SYSCFG 盘上的 cyberfield-firstboot.ps1 落到
    #    C:\cyberfield\firstboot.ps1，并注册 CyberFieldFirstBoot ONSTART 任务。
    #    运行时（network_init="windows"）由 libvirt provider 挂 SYSNET seed ISO，
    #    该任务消费 windows.json → 配 IP/路由/DNS、建 sysbox 控制账号、开 WinRM 5985，
    #    sysbox 控制面即可经 WinRM 访问本 DC（域名漏洞链的活路）。
    $fc = $null
    $answer = Get-Volume -FileSystemLabel 'OEMDRV' -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($answer) { $fc = Join-Path "$(($answer.DriveLetter)):" 'cyberfield-firstboot.ps1' }
    New-Item -ItemType Directory -Force -Path C:\cyberfield | Out-Null
    if ($fc -and (Test-Path $fc)) {
        Copy-Item -Path $fc -Destination C:\cyberfield\firstboot.ps1 -Force
    } elseif (-not (Test-Path C:\cyberfield\firstboot.ps1)) {
        throw 'cyberfield-firstboot.ps1 not staged; WinRM seed channel unavailable'
    }
    & schtasks.exe /Create /TN CyberFieldFirstBoot /TR "powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\cyberfield\firstboot.ps1" /SC ONSTART /RU SYSTEM /RL HIGHEST /F | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not register CyberFieldFirstBoot task' }

    # 5) WinRM 控制面：Basic auth + AllowUnencrypted + 5985 放行（firstboot 启用
    #    PSRemoting 时 host 才能用 seed 凭据收敛）。
    try {
        Enable-PSRemoting -Force -SkipNetworkProfileCheck | Out-Null
        Set-Item -Path WSMan:\localhost\Service\Auth\Basic -Value $true -ErrorAction SilentlyContinue
        Set-Item -Path WSMan:\localhost\Service\AllowUnencrypted -Value $true -ErrorAction SilentlyContinue
        if (-not (Get-NetFirewallRule -Name 'sysbox-winrm-http' -ErrorAction SilentlyContinue)) {
            New-NetFirewallRule -Name 'sysbox-winrm-http' -DisplayName 'Sysbox WinRM control' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 5985 | Out-Null
        }
    } catch {
        Write-Output "non-fatal: WinRM bootstrap failed: $($_.Exception.Message)"
    }

    Set-Service -Name QEMU-GA -StartupType Automatic
    Start-Service -Name QEMU-GA -ErrorAction SilentlyContinue
    $a = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\SysboxBuild\run-finalize-dc.ps1'
    # Start explicitly below. Keep the one-shot recovery trigger outside the
    # task execution limit so it cannot interrupt finalization at the boundary.
    $t = New-ScheduledTaskTrigger -Once -At (Get-Date).AddDays(1)
    $p = New-ScheduledTaskPrincipal -UserId SYSTEM -LogonType ServiceAccount -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Hours 4) -StartWhenAvailable -MultipleInstances IgnoreNew
    Register-ScheduledTask -TaskName SysboxADFinalize -Action $a -Trigger $t -Principal $p -Settings $settings -Force | Out-Null
    Start-ScheduledTask -TaskName SysboxADFinalize
    Set-Content -Path C:\sysbox-image-build.complete -Value 'complete'
    & schtasks.exe /Delete /TN SysboxADFinish /F | Out-Null
    Write-Output 'Generic-base live instance remains running'
} catch {
    $_ | Out-File C:\sysbox\finish-error.txt
    throw
} finally {
    Stop-Transcript | Out-Null
}
