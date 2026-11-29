$ErrorActionPreference='Stop'; $ip=(Get-Content C:\sysbox\member-ip.txt -Raw).Trim(); $end=(Get-Date).AddMinutes(60)
Add-Type -AssemblyName System.Security
while((Get-Date)-lt $end){try{Import-Module ActiveDirectory -ErrorAction Stop; $m=Get-ADComputer -Filter "SamAccountName -eq 'MEMBER01$'" -ErrorAction SilentlyContinue; if($m -and (Test-NetConnection $ip -Port 445 -InformationLevel Quiet)){break}}catch{}; Start-Sleep 5}
if(-not $m -or -not(Test-NetConnection $ip -Port 445 -InformationLevel Quiet)){throw 'Member SMB readiness timeout'}
$path='C:\sysbox\challenge-flag.secret'; $e=[Text.Encoding]::UTF8.GetBytes('sysbox-generic-dc-flag-v1'); $c=[IO.File]::ReadAllBytes($path)
$b=[Security.Cryptography.ProtectedData]::Unprotect($c,$e,[Security.Cryptography.DataProtectionScope]::LocalMachine); $env:FLAG=[Text.Encoding]::ASCII.GetString($b).Trim(); [Array]::Clear($b,0,$b.Length)
$child=Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -ArgumentList @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File','C:\SysboxBuild\flaglization.ps1') -Wait -PassThru -WindowStyle Hidden; if($child.ExitCode -ne 0){throw 'flaglization failed'}; $env:FLAG=$null; Remove-Item $path -Force
$child=Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -ArgumentList @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File','C:\SysboxBuild\seed-rdcd.ps1') -Wait -PassThru -WindowStyle Hidden; if($child.ExitCode -ne 0){throw 'source RBCD seeding failed'}
Set-Content C:\Sysbox\source-rbcd-seed.complete complete
