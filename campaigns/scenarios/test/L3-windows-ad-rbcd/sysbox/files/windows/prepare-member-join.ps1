$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Security
$dcIp=$env:AD_DC_IP
if(-not $dcIp -or $env:JOIN_SEED -notmatch '^[0-9a-f]{64}$'){throw 'Missing member join inputs'}
. C:/SysboxBuild/join-secret.ps1
$seed=[Text.Encoding]::ASCII.GetBytes($env:JOIN_SEED)
$env:JOIN_SEED=$null
try {
    $password=Get-RbcdJoinPassword $seed
} finally {
    [Array]::Clear($seed,0,$seed.Length)
}
New-Item -ItemType Directory -Force -Path C:\sysbox,C:\SysboxBuild,C:\cyberfield|Out-Null
[IO.File]::WriteAllText('C:\sysbox\member-join.json',(@{dc_ip=$dcIp}|ConvertTo-Json -Compress),[Text.Encoding]::ASCII)
$entropy=[Text.Encoding]::UTF8.GetBytes('sysbox-member-join-v1')
$plain=[Text.Encoding]::UTF8.GetBytes($password)
$cipher=[Security.Cryptography.ProtectedData]::Protect($plain,$entropy,[Security.Cryptography.DataProtectionScope]::LocalMachine)
[IO.File]::WriteAllBytes('C:\sysbox\member-join.secret',$cipher)
[Array]::Clear($plain,0,$plain.Length); $password=$null
& icacls.exe 'C:\sysbox\member-join.secret' /inheritance:r /grant:r '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null
if($LASTEXITCODE -ne 0){throw 'Could not restrict member join credential ACL'}
$a=New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\join-member.ps1'
# Start explicitly below. Keep the one-shot recovery trigger outside the task
# execution limit so it cannot interrupt the same long-running join attempt.
$t=New-ScheduledTaskTrigger -Once -At (Get-Date).AddDays(1)
$p=New-ScheduledTaskPrincipal -UserId SYSTEM -LogonType ServiceAccount -RunLevel Highest
$s=New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Hours 4) -StartWhenAvailable -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName SysboxMemberJoin -Action $a -Trigger $t -Principal $p -Settings $s -Force|Out-Null
Start-ScheduledTask -TaskName SysboxMemberJoin
