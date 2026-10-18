param([switch]$Continue)
$ErrorActionPreference = 'Stop'
$task = 'Sysbox-S31-Continue'
$rebootTask = 'Sysbox-S31-Reboot'
$httpTask = 'Sysbox-S31-DeployHTTP'
$domain = 'arena.test'
$computerName = 'APP01'
$joinPendingPath = 'C:\sysbox\s3-1-join-pending'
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
Set-Content -Path 'C:\sysbox\dc-ip.txt' -Value $dc -Encoding ASCII

$alias = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name
if ($alias) { Set-DnsClientServerAddress -InterfaceAlias $alias -ServerAddresses $dc }

for ($i = 0; $i -lt 90; $i++) {
  try {
    if ((Test-Connection $dc -Count 1 -Quiet) -and
        (Resolve-DnsName $domain -Server $dc -ErrorAction Stop)) { break }
  } catch {}
  if ($i -eq 89) { throw "DC $dc unavailable" }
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
  $cred = New-Object System.Management.Automation.PSCredential(
    "$domain\stage3-joiner", (ConvertTo-SecureString 'Join2026!S3' -AsPlainText -Force))
  if ($cs.PartOfDomain -and $cs.Domain -ieq $domain) {
    Rename-Computer -NewName $computerName -DomainCredential $cred -Force -ErrorAction Stop
  } else {
    for ($i = 0; $i -lt 24; $i++) {
      try {
        Add-Computer -DomainName $domain -NewName $computerName -Credential $cred -Force -ErrorAction Stop
        break
      } catch {
        if ($_.FullyQualifiedErrorId -like 'AddComputerToSameDomain*') {
          Rename-Computer -NewName $computerName -DomainCredential $cred -Force -ErrorAction Stop
          break
        }
        if ($i -eq 23) { throw }
        Start-Sleep 5
      }
    }
  }
  Set-Content -Path $joinPendingPath -Value 'reboot' -Encoding ASCII
  $action = New-ScheduledTaskAction -Execute 'PowerShell.exe' -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\app-stage3.ps1 -Continue'
  $trigger = New-ScheduledTaskTrigger -AtStartup
  $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 15)
  Register-ScheduledTask -TaskName $task -Action $action -Trigger $trigger -Settings $settings -User SYSTEM -RunLevel Highest -Force | Out-Null
  Request-DeferredRestart
  exit 0
}

for ($i = 0; $i -lt 90; $i++) {
  $cs = Get-CimInstance Win32_ComputerSystem
  if ($cs.PartOfDomain -and $cs.Domain -ieq $domain) { break }
  Start-Sleep 5
}
$cs = Get-CimInstance Win32_ComputerSystem
if (-not ($cs.PartOfDomain -and $cs.Domain -ieq $domain -and $cs.Name -ieq $computerName)) { throw "APP01 is not active as a unique member of $domain" }

$svc = 'svc_deploy@arena.test'
for ($i = 0; $i -lt 90; $i++) {
  try {
    ([System.Security.Principal.NTAccount]$svc).Translate([System.Security.Principal.SecurityIdentifier]) | Out-Null
    break
  } catch {
    if ($i -eq 89) { throw 'svc_deploy identity unavailable' }
    Start-Sleep 5
  }
}
New-Item -ItemType Directory -Path 'C:\Challenge\S3-1\Deploy' -Force | Out-Null
Set-Content -Path 'C:\Challenge\S3-1\Deploy\deploy.config.bak' -Value '<add key="ServiceUser" value="ARENA\svc_deploy"/><add key="ServicePassword" value="Winter2026!Deploy"/>' -Encoding ASCII
Set-Content -Path 'C:\Challenge\S3-1\Deploy\README.txt' -Value 'Deployment backup. Use the service account only for the next hop.' -Encoding ASCII
if (Get-SmbShare -Name Deploy -ErrorAction SilentlyContinue) {
  Remove-SmbShare -Name Deploy -Force -ErrorAction SilentlyContinue
}
Get-NetFirewallRule -DisplayName 'S3-1 Deploy SMB' -ErrorAction SilentlyContinue |
  Remove-NetFirewallRule -ErrorAction SilentlyContinue

# The team network can retrieve the exposed backup over HTTP. Domain SMB from
# the OPS guest is not reliable across the supported Windows image baseline.
& netsh.exe http add urlacl url=http://+:8080/ user='NT AUTHORITY\SYSTEM' 2>&1 | Out-Null
$teamSubnet = ($dc -replace '\.\d+$', '.0') + '/24'
New-NetFirewallRule -DisplayName 'S3-1 Deploy HTTP' -Direction Inbound -Protocol TCP `
  -LocalPort 8080 -RemoteAddress $teamSubnet -Profile Any -Action Allow `
  -ErrorAction SilentlyContinue | Out-Null

if (Get-ScheduledTask -TaskName $httpTask -ErrorAction SilentlyContinue) {
  Stop-ScheduledTask -TaskName $httpTask -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $httpTask -Confirm:$false -ErrorAction SilentlyContinue
}
$httpAction = New-ScheduledTaskAction -Execute 'PowerShell.exe' `
  -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\app-deploy-http.ps1'
$httpTrigger = New-ScheduledTaskTrigger -AtStartup
$httpSettings = New-ScheduledTaskSettingsSet -StartWhenAvailable `
  -ExecutionTimeLimit (New-TimeSpan -Days 7) `
  -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
$httpPrincipal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' `
  -LogonType ServiceAccount -RunLevel Highest
Register-ScheduledTask -TaskName $httpTask -Action $httpAction `
  -Trigger $httpTrigger -Settings $httpSettings -Principal $httpPrincipal -Force | Out-Null
Start-ScheduledTask -TaskName $httpTask

$httpReady = $false
for ($i = 0; $i -lt 30; $i++) {
  try {
    $response = Invoke-WebRequest -UseBasicParsing `
      -Uri 'http://127.0.0.1:8080/deploy.config.bak' -TimeoutSec 3
    if ($response.StatusCode -eq 200 -and $response.Content -match 'svc_deploy') {
      $httpReady = $true
      break
    }
  } catch {}
  Start-Sleep -Seconds 1
}
if (-not $httpReady) { throw 'S3 APP deployment HTTP endpoint did not become ready' }

Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
Remove-Item $joinPendingPath -Force -ErrorAction SilentlyContinue
Set-Content -Path 'C:\sysbox\s3-1-ready' -Value 'ready' -Encoding ASCII
