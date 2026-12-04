# finish-member.ps1 — post-join boot pass for the AD member image.
# Installs the QEMU Guest Agent, opens ICMP for convergence probing, writes the
# completion marker and powers the build VM off.
$ErrorActionPreference = 'Stop'
Start-Transcript -Path C:\sysbox\finish-member.log -Append | Out-Null
try {
    if (-not (Get-Service -Name QEMU-GA -ErrorAction SilentlyContinue)) { throw 'QEMU-GA is missing from the generic Windows management base' }
    Set-Service -Name QEMU-GA -StartupType Automatic
    Start-Service -Name QEMU-GA -ErrorAction SilentlyContinue

    if (-not (Get-NetFirewallRule -DisplayName 'Sysbox ICMPv4' -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -DisplayName 'Sysbox ICMPv4' -Direction Inbound -Protocol ICMPv4 -IcmpType 8 -Action Allow | Out-Null
    }

    # Challenge lab: psexec uploads RemComSvc, which Defender flags as a
    # HackTool and deletes, producing STATUS_PIPE_BROKEN in the attack chain.
    # Disable real-time/behavior monitoring and exclude the chain paths so the
    # psexec step is reproducible for contestants.
    try {
        Add-MpPreference -ExclusionPath 'C:\Windows','C:\Temp','C:\Flags','C:\cyberfield' -ErrorAction SilentlyContinue
        Set-MpPreference -DisableRealtimeMonitoring $true -ErrorAction SilentlyContinue
        Set-MpPreference -DisableIOAVProtection $true -ErrorAction SilentlyContinue
        Set-MpPreference -DisableBehaviorMonitoring $true -ErrorAction SilentlyContinue
        Set-MpPreference -DisableScriptScanning $true -ErrorAction SilentlyContinue
        Set-MpPreference -DisableBlockAtFirstSeen $true -ErrorAction SilentlyContinue
        Write-Output 'Defender lab exclusions applied'
    } catch {
        Write-Output "non-fatal: Defender config failed: $($_.Exception.Message)"
    }

    # SMB is needed by the challenge chain (psexec/secretsdump/smbclient).
    Set-Service LanmanServer -StartupType Automatic -ErrorAction SilentlyContinue
    Start-Service LanmanServer -ErrorAction SilentlyContinue
    if (-not (Get-NetFirewallRule -Name 'sysbox-smb' -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -Name 'sysbox-smb' -DisplayName 'Sysbox SMB' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow | Out-Null
    }

    # WinRM-firstboot consumer (same as DC): drop cyberfield-firstboot.ps1 and
    # register CyberFieldFirstBoot ONSTART so the live stack controls this member
    # over WinRM (network_init="windows" seed channel).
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

    $hardening = Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -ArgumentList @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File','C:\sysbox\harden-member.ps1') -Wait -PassThru -WindowStyle Hidden
    if ($hardening.ExitCode -ne 0) { throw 'harden-member.ps1 failed' }
    Set-Content -Path C:\sysbox-image-build.complete -Value 'complete'
    & schtasks.exe /Delete /TN SysboxJoinFinish /F | Out-Null
    Write-Output 'Generic-base member setup complete; leaving the challenge VM running'
} catch {
    $_ | Out-File C:\sysbox\finish-member-error.txt
    throw
} finally {
    Stop-Transcript | Out-Null
}
