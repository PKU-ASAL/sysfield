$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Path C:\sysbox -Force | Out-Null
Start-Transcript -Path C:\sysbox\bootstrap.log -Append | Out-Null
try {
    # Generic base already contains VirtIO and QEMU-GA from the shared management layer.
    Copy-Item 'C:\SysboxBuild\finish.ps1' 'C:\sysbox\finish.ps1' -Force
    New-Item -ItemType Directory -Path C:\cyberfield -Force | Out-Null
    Copy-Item 'C:\SysboxBuild\cyberfield-firstboot.ps1' 'C:\cyberfield\firstboot.ps1' -Force
    Copy-Item 'C:\SysboxBuild\set-flag.ps1' 'C:\sysbox\set-flag.ps1' -Force
    if (-not (Get-Service -Name QEMU-GA -ErrorAction SilentlyContinue)) { throw 'QEMU-GA is missing from the generic Windows management base' }
    Set-Service -Name QEMU-GA -StartupType Automatic
    if ($env:COMPUTERNAME -ne 'DC01') {
        Rename-Computer -NewName 'DC01' -Force
        Restart-Computer -Force
        exit 0
    }
    if (Test-Path 'C:\sysbox\ad-forest-installed') {
        & schtasks.exe /Delete /TN SysboxADBootstrap /F | Out-Null
        exit 0
    }
    & schtasks.exe /Create /TN SysboxADFinish /TR 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\sysbox\finish.ps1' /SC ONSTART /RU SYSTEM /F | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not register AD setup task' }
    Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' AutoAdminLogon '0'
    Remove-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' DefaultPassword -ErrorAction SilentlyContinue
    # The pinned server2025-ad-ds image already contains this role. Use its
    # installed deployment module directly, matching the other Windows AD cases.
    Import-Module ADDSDeployment -ErrorAction Stop
    Get-Command -Name Install-ADDSForest -ErrorAction Stop | Out-Null
    $password = ConvertTo-SecureString (([guid]::NewGuid().ToString('N')) + 'Aa1!') -AsPlainText -Force
    Install-ADDSForest -DomainName 'arena.test' -DomainNetbiosName 'ARENA' -InstallDns `
        -SafeModeAdministratorPassword $password -NoRebootOnCompletion -Force
    Set-Content -Path 'C:\sysbox\ad-forest-installed' -Value 'complete'
    Restart-Computer -Force
} catch {
    $_ | Out-File C:\sysbox\bootstrap-error.txt
    throw
} finally {
    Stop-Transcript | Out-Null
}
