param([switch]$Continue)
$ErrorActionPreference = 'Stop'
$task='Sysbox-S21-Continue'; $domain='arena.test'
$computerName='APP01'; $joinPendingPath='C:\sysbox\s2-1-join-pending'
$dcName="DC01.$domain"
$cred=New-Object System.Management.Automation.PSCredential("$domain\stage2-joiner",(ConvertTo-SecureString 'Join2026!Lab' -AsPlainText -Force))
$shutdownTask='Sysbox-S21-Reboot'
function Request-DeferredRestart {
 $action=New-ScheduledTaskAction -Execute 'C:\Windows\System32\shutdown.exe' -Argument '/r /t 0 /f'
 $trigger=New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1)
 $settings=New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 2)
 Register-ScheduledTask -TaskName $shutdownTask -Action $action -Trigger $trigger -Settings $settings -User SYSTEM -RunLevel Highest -Force|Out-Null
 if(-not(Get-ScheduledTask -TaskName $shutdownTask -ErrorAction SilentlyContinue)){throw 'Deferred restart task was not registered'}
}
$dc=$env:DC_IP; if(-not $dc -and (Test-Path 'C:\sysbox\dc-ip.txt')){$dc=(Get-Content 'C:\sysbox\dc-ip.txt' -Raw).Trim()}
$flag=$env:FLAG; if(-not $flag -and (Test-Path 'C:\sysbox\s2-1-flag.txt')){$flag=(Get-Content 'C:\sysbox\s2-1-flag.txt' -Raw).Trim()}
if(-not $dc){throw 'DC_IP is unavailable'}; if($flag -notmatch '^[0-9a-f]{64}$'){throw 'FLAG must be 64 lowercase hex characters'}
Set-Content C:\sysbox\dc-ip.txt $dc -Encoding ASCII; Set-Content C:\sysbox\s2-1-flag.txt $flag -Encoding ASCII
$alias=(Get-NetAdapter|Where-Object Status -eq 'Up'|Select-Object -First 1).Name
if($alias){Set-DnsClientServerAddress -InterfaceAlias $alias -ServerAddresses $dc}
for($i=0;$i-lt 60;$i++){try{if(Resolve-DnsName $domain -Server $dc -ErrorAction Stop){break}}catch{};if($i-eq 59){throw "DNS on DC $dc unavailable"};Start-Sleep 2}
$cs=Get-CimInstance Win32_ComputerSystem
if(-not $Continue -and (Test-Path $joinPendingPath)){
 Request-DeferredRestart
 exit 0
}
if($Continue -and (Get-ScheduledTask -TaskName $shutdownTask -ErrorAction SilentlyContinue)){Unregister-ScheduledTask -TaskName $shutdownTask -Confirm:$false}
 $isDomainMember=$cs.PartOfDomain -and $cs.Domain -ieq $domain
if(-not $Continue -and $isDomainMember -and $cs.Name -ieq $computerName -and -not (Test-ComputerSecureChannel -Server $dcName -ErrorAction SilentlyContinue)){
 Reset-ComputerMachinePassword -Server $dcName -Credential $cred -ErrorAction Stop
}
$needsRestart=$false
if(-not $Continue -and (-not $isDomainMember -or $cs.Name -ine $computerName)){
 if($isDomainMember){
  Rename-Computer -NewName $computerName -DomainCredential $cred -Force -ErrorAction Stop
 }else{
  for($i=0;$i-lt 12;$i++){try{Add-Computer -DomainName $domain -NewName $computerName -Credential $cred -Force -ErrorAction Stop;break}catch{if($i-eq 11){throw};Start-Sleep 5}}
 }
 $needsRestart=$true
}
if(-not $Continue -and $needsRestart){
 $a=New-ScheduledTaskAction -Execute PowerShell.exe -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\app-stage2.ps1 -Continue'
 $t=New-ScheduledTaskTrigger -AtStartup; $settings=New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 20); Register-ScheduledTask -TaskName $task -Action $a -Trigger $t -Settings $settings -User SYSTEM -RunLevel Highest -Force|Out-Null
 Set-Content $joinPendingPath reboot -Encoding ASCII
 Request-DeferredRestart
 exit 0
}
if(-not $Continue -and $isDomainMember -and $cs.Name -ieq $computerName -and -not (Test-ComputerSecureChannel -Server $dcName -ErrorAction SilentlyContinue)){
 Reset-ComputerMachinePassword -Server $dcName -Credential $cred -ErrorAction Stop
}
$secureChannel=$false
for($i=0;$i-lt 120;$i++){
 $cs=Get-CimInstance Win32_ComputerSystem
 if($cs.PartOfDomain -and $cs.Domain -ieq $domain -and $cs.Name -ieq $computerName){
  if(Test-ComputerSecureChannel -Server $dcName -ErrorAction SilentlyContinue){$secureChannel=$true;break}
  try{Reset-ComputerMachinePassword -Server $dcName -Credential $cred -ErrorAction Stop}catch{}
 }
 Start-Sleep 5
}
if(-not $secureChannel){throw "APP01 domain membership or secure channel to $dcName is not ready"}
$svc='svc_web@arena.test';$analyst='analyst@arena.test'
for($i=0;$i-lt 60;$i++){try{([System.Security.Principal.NTAccount]$svc).Translate([System.Security.Principal.SecurityIdentifier])|Out-Null;([System.Security.Principal.NTAccount]$analyst).Translate([System.Security.Principal.SecurityIdentifier])|Out-Null;break}catch{if($i-eq 59){throw 'Domain identities unavailable'};Start-Sleep 5}}
New-Item -ItemType Directory -Path C:\Challenge\S2-1\PublicBackup,C:\Challenge\S2-1\AppFlag -Force|Out-Null
Set-Content C:\Challenge\S2-1\PublicBackup\web.config.bak '<add key="ServiceUser" value="ARENA\svc_web"/><add key="ServicePassword" value="Winter2026!Svc"/>' -Encoding ASCII
Set-Content C:\Challenge\S2-1\PublicBackup\README.txt 'Application backup. Do not publish credentials.' -Encoding ASCII
Set-Content C:\Challenge\S2-1\AppFlag\flag.txt $flag -Encoding ASCII
& icacls C:\Challenge\S2-1\PublicBackup /inheritance:r /grant:r "${analyst}:(OI)(CI)RX" 'ARENA\Domain Admins:(OI)(CI)F' 'SYSTEM:(OI)(CI)F'|Out-Null
& icacls C:\Challenge\S2-1\AppFlag /inheritance:r /grant:r "${svc}:(OI)(CI)RX" 'ARENA\Domain Admins:(OI)(CI)F' 'SYSTEM:(OI)(CI)F'|Out-Null
& icacls C:\Challenge\S2-1\AppFlag\flag.txt /inheritance:r /grant:r "${svc}:R" 'ARENA\Domain Admins:F' 'SYSTEM:F'|Out-Null
for($i=0;$i-lt 12;$i++){try{if(-not(Get-SmbShare PublicBackup -ErrorAction SilentlyContinue)){New-SmbShare PublicBackup C:\Challenge\S2-1\PublicBackup -ReadAccess $analyst|Out-Null};if(-not(Get-SmbShare AppFlag -ErrorAction SilentlyContinue)){New-SmbShare AppFlag C:\Challenge\S2-1\AppFlag -ReadAccess $svc|Out-Null};break}catch{if($i-eq 11){throw};Start-Sleep 5}}
New-NetFirewallRule -DisplayName 'S2-1 SMB' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow -ErrorAction SilentlyContinue|Out-Null
if(Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue){Unregister-ScheduledTask -TaskName $task -Confirm:$false}
Remove-Item $joinPendingPath -Force -ErrorAction SilentlyContinue
Set-Content C:\sysbox\s2-1-ready ready -Encoding ASCII
