# join-member.ps1 — first-logon pass for the AD member machine image build.
# Joins this Server to arena.test using joinadmin, then registers the ONSTART
# task that runs finish-member.ps1 on the post-join boot (QGA + completion
# marker + shutdown). Add-Computer -Restart powers the machine down and back up.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Security
Start-Transcript -Path C:\sysbox\join.log -Append | Out-Null
try {
    Set-Service -Name QEMU-GA -StartupType Automatic -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force -Path C:\sysbox | Out-Null

    # 默认 libvirt 网络的 dnsmasq 不认识 arena.test；把 DNS 指向构建用 DC，
    # 之后 Add-Computer 才能解析域与 dc.arena.test。
    $joinConfig = Get-Content 'C:\sysbox\member-join.json' -Raw | ConvertFrom-Json
    $dcIp = [string]$joinConfig.dc_ip
    if ($dcIp -and $dcIp -ne '127.0.0.1') {
        $adapter = Get-NetAdapter | Where-Object { $_.Status -eq 'Up' } | Select-Object -First 1
        if (-not $adapter) { throw 'No up network adapter for AD DNS configuration' }
        Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ServerAddresses $dcIp -ErrorAction Stop
        Clear-DnsClientCache
    }

    $ready = $false
    for ($i = 0; $i -lt 540; $i++) {
        try { $null = Resolve-DnsName dc.arena.test -ErrorAction Stop; $ready = $true; break }
        catch { Start-Sleep -Seconds 5 }
    }
    if (-not $ready) { throw 'arena.test DNS did not become resolvable during member join' }

    # Provision the completion pass to run after Add-Computer -Restart reboots.
    & schtasks.exe /Delete /TN SysboxJoinFinish /F | Out-Null
    & schtasks.exe /Create /TN SysboxJoinFinish `
        /TR 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\sysbox\finish-member.ps1' `
        /SC ONSTART /RU SYSTEM /F | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not register post-join finish task' }

    $entropy = [System.Text.Encoding]::UTF8.GetBytes('sysbox-member-join-v1')
    $cipher = [System.IO.File]::ReadAllBytes('C:\sysbox\member-join.secret')
    $plain = [System.Security.Cryptography.ProtectedData]::Unprotect($cipher, $entropy, [System.Security.Cryptography.DataProtectionScope]::LocalMachine)
    $joinPassword = [System.Text.Encoding]::UTF8.GetString($plain)
    [Array]::Clear($plain, 0, $plain.Length)
    Remove-Item 'C:\sysbox\member-join.secret' -Force
    $pass = ConvertTo-SecureString $joinPassword -AsPlainText -Force
    $joinPassword = $null
    $cred = New-Object System.Management.Automation.PSCredential('ARENA\joinadmin', $pass)
    & schtasks.exe /Delete /TN SysboxMemberJoin /F | Out-Null
    & Add-Computer -DomainName 'arena.test' -NewName 'MEMBER01' -Credential $cred -Restart -Force
} catch {
    $_ | Out-File C:\sysbox\join-error.txt
    throw
} finally {
    Stop-Transcript | Out-Null
}