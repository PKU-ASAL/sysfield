param([Parameter(Mandatory=$true)][string]$MemberIp)
$ErrorActionPreference='Stop'; $flag=$env:FLAG
Add-Type -AssemblyName System.Security
if($flag -notmatch '^[0-9a-f]{64}$'){throw 'Invalid flag format'}
New-Item -ItemType Directory -Force -Path C:\sysbox,C:\SysboxBuild|Out-Null
$e=[Text.Encoding]::UTF8.GetBytes('sysbox-generic-dc-flag-v1'); $b=[Text.Encoding]::ASCII.GetBytes($flag)
$c=[Security.Cryptography.ProtectedData]::Protect($b,$e,[Security.Cryptography.DataProtectionScope]::LocalMachine)
[IO.File]::WriteAllBytes('C:\sysbox\challenge-flag.secret',$c); [Array]::Clear($b,0,$b.Length); $env:FLAG=$null
Set-Content C:\sysbox\member-ip.txt $MemberIp -NoNewline
$a=New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\SysboxBuild\bootstrap-generic.ps1'
$t=New-ScheduledTaskTrigger -AtStartup; $p=New-ScheduledTaskPrincipal -UserId SYSTEM -LogonType ServiceAccount -RunLevel Highest
$s=New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Hours 2) -StartWhenAvailable
Register-ScheduledTask -TaskName SysboxADBootstrap -Action $a -Trigger $t -Principal $p -Settings $s -Force|Out-Null
Start-ScheduledTask -TaskName SysboxADBootstrap
