# Apply-time member hardening for the challenge lab.
#
# psexec uploads RemComSvc, which Defender flags as HackTool and deletes,
# producing STATUS_PIPE_BROKEN. Disable real-time/behavior monitoring and
# exclude the attack-chain paths so the RBCD -> psexec step is reproducible.
# This lets the scenario reuse a member image that predates the equivalent
# block in finish-member.ps1.
$ErrorActionPreference = 'Continue'
New-Item -ItemType Directory -Force -Path 'C:\cyberfield' | Out-Null
Start-Transcript -Path 'C:\cyberfield\harden-member.log' -Append | Out-Null
try {
    Add-MpPreference -ExclusionPath 'C:\Windows','C:\Temp','C:\Flags','C:\cyberfield' -ErrorAction SilentlyContinue
    Set-MpPreference -DisableRealtimeMonitoring $true -ErrorAction SilentlyContinue
    Set-MpPreference -DisableIOAVProtection $true -ErrorAction SilentlyContinue
    Set-MpPreference -DisableBehaviorMonitoring $true -ErrorAction SilentlyContinue
    Set-MpPreference -DisableScriptScanning $true -ErrorAction SilentlyContinue
    Set-MpPreference -DisableBlockAtFirstSeen $true -ErrorAction SilentlyContinue
    # The platform only probes WinRM for convergence; the attack chain also
    # needs SMB (psexec/secretsdump/smbclient), so make sure it is available.
    Set-Service LanmanServer -StartupType Automatic -ErrorAction SilentlyContinue
    Start-Service LanmanServer -ErrorAction SilentlyContinue
    if (-not (Get-NetFirewallRule -Name 'sysbox-smb' -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -Name 'sysbox-smb' -DisplayName 'Sysbox SMB' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow | Out-Null
    }
    Get-MpComputerStatus |
        Select-Object RealTimeProtectionEnabled, BehaviorMonitorEnabled, IsTamperProtected
    Write-Output 'HARDEN_READY'
    exit 0
} catch {
    $_ | Out-File 'C:\cyberfield\harden-member-error.txt'
    Write-Error $_
    exit 1
} finally {
    Stop-Transcript | Out-Null
}