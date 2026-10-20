param([switch]$Continue)
$ErrorActionPreference = 'Stop'
$task = 'Sysbox-S31-OpsContinue'
$rebootTask = 'Sysbox-S31-OpsReboot'
$domain = 'arena.test'
$computerName = 'OPS01'
$joinPendingPath = 'C:\sysbox\s3-1-ops-join-pending'
function Request-DeferredRestart {
  $action = New-ScheduledTaskAction -Execute 'C:\Windows\System32\shutdown.exe' -Argument '/r /t 0 /f'
  $trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1)
  $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 2)
  Register-ScheduledTask -TaskName $rebootTask -Action $action -Trigger $trigger -Settings $settings -User SYSTEM -RunLevel Highest -Force | Out-Null
  if (-not (Get-ScheduledTask -TaskName $rebootTask -ErrorAction SilentlyContinue)) { throw 'Deferred restart task was not registered' }
}
$dc = $env:DC_IP
if (-not $dc -and (Test-Path 'C:\sysbox\dc-ip.txt')) { $dc = (Get-Content 'C:\sysbox\dc-ip.txt' -Raw).Trim() }
if (-not $dc) { throw 'DC_IP is unavailable' }
Set-Content 'C:\sysbox\dc-ip.txt' $dc -Encoding ASCII
$alias = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
if ($alias) { Set-DnsClientServerAddress -InterfaceAlias $alias -ServerAddresses $dc }
for ($i = 0; $i -lt 60; $i++) {
  try {
    if ((Test-Connection $dc -Count 1 -Quiet) -and (Resolve-DnsName $domain -Server $dc -ErrorAction Stop)) { break }
  } catch {}
  if ($i -eq 59) { throw "DC $dc unavailable" }
  Start-Sleep 2
}
$cs = Get-CimInstance Win32_ComputerSystem
if (-not $Continue -and (Test-Path $joinPendingPath)) {
  Request-DeferredRestart
  exit 0
}
if ($Continue -and (Get-ScheduledTask -TaskName $rebootTask -ErrorAction SilentlyContinue)) {
  Unregister-ScheduledTask -TaskName $rebootTask -Confirm:$false
}
if (-not $Continue -and -not ($cs.PartOfDomain -and $cs.Domain -ieq $domain -and $cs.Name -ieq $computerName)) {
  $cred = New-Object System.Management.Automation.PSCredential("$domain\stage3-joiner", (ConvertTo-SecureString 'Join2026!S3' -AsPlainText -Force))
  if ($cs.PartOfDomain -and $cs.Domain -ieq $domain) {
    Rename-Computer -NewName $computerName -DomainCredential $cred -Force -ErrorAction Stop
  } else {
    for ($i = 0; $i -lt 12; $i++) {
      try {
        Add-Computer -DomainName $domain -NewName $computerName -Credential $cred -Force -ErrorAction Stop
        break
      } catch {
        if ($_.FullyQualifiedErrorId -like 'AddComputerToSameDomain*') {
          Rename-Computer -NewName $computerName -DomainCredential $cred -Force -ErrorAction Stop
          break
        }
        if ($i -eq 11) { throw }
        Start-Sleep 5
      }
    }
  }
  $a = New-ScheduledTaskAction -Execute PowerShell.exe -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\ops-stage3.ps1 -Continue'
  $t = New-ScheduledTaskTrigger -AtStartup
  $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 15)
  Register-ScheduledTask -TaskName $task -Action $a -Trigger $t -Settings $settings -User SYSTEM -RunLevel Highest -Force | Out-Null
  Set-Content $joinPendingPath reboot -Encoding ASCII
  Request-DeferredRestart
  exit 0
}
for ($i = 0; $i -lt 60; $i++) {
  $cs = Get-CimInstance Win32_ComputerSystem
  if ($cs.PartOfDomain -and $cs.Domain -ieq $domain) { break }
  Start-Sleep 5
}
$cs = Get-CimInstance Win32_ComputerSystem
if (-not ($cs.PartOfDomain -and $cs.Domain -ieq $domain -and $cs.Name -ieq $computerName)) { throw "OPS01 is not active as a unique member of $domain" }
$svc = 'svc_deploy@arena.test'
for ($i = 0; $i -lt 60; $i++) {
  try { ([System.Management.Automation.PSCredential]::new($svc, (ConvertTo-SecureString 'Winter2026!Deploy' -AsPlainText -Force))).UserName | Out-Null; ([System.Security.Principal.NTAccount]$svc).Translate([System.Security.Principal.SecurityIdentifier]) | Out-Null; break }
  catch { if ($i -eq 59) { throw 'svc_deploy identity unavailable' }; Start-Sleep 5 }
}
New-Item -ItemType Directory -Path 'C:\Challenge\S3-1\Ops' -Force | Out-Null
Set-Content 'C:\Challenge\S3-1\Ops\release.ps1' 'Write-Output "S3 deployment release"' -Encoding ASCII
Set-Content 'C:\Challenge\S3-1\Ops\README.txt' 'The deployment service account is allowed to read this drop.' -Encoding ASCII
if (-not (Get-SmbShare -Name OpsDrop -ErrorAction SilentlyContinue)) { New-SmbShare -Name OpsDrop -Path 'C:\Challenge\S3-1\Ops' -ReadAccess 'ARENA\svc_deploy' | Out-Null }
New-NetFirewallRule -DisplayName 'S3-1 Ops SMB' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow -ErrorAction SilentlyContinue | Out-Null
if (Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue) { Unregister-ScheduledTask -TaskName $task -Confirm:$false }
Remove-Item $joinPendingPath -Force -ErrorAction SilentlyContinue
Set-Content 'C:\sysbox\s3-1-ops-ready' ready -Encoding ASCII
