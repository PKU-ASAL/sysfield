$ErrorActionPreference = 'Stop'
# QGA guest-exec replaces PATH when passing a provisioner environment. Restore
# the Windows system paths so ipconfig and SQL setup helpers resolve reliably.
$env:PATH = 'C:\Windows\System32;C:\Windows;C:\Windows\System32\WindowsPowerShell\v1.0;C:\Windows\System32\Wbem;' + $env:PATH
# Media path and the domain used to verify DNS both come from the caller. This
# script is generic SQL Server provisioning, so no forest name is baked in.
$media = if ($env:SQL_MEDIA) { $env:SQL_MEDIA } else { 'C:\ProgramData\Sysbox\L4\SQL2019Express\SQLEXPR_x64_ENU.exe' }
$dc = $env:DC_IP
$domain = $env:SQL_JOIN_DOMAIN
if (-not $domain) {
    throw 'SQL_JOIN_DOMAIN must name the domain whose LDAP SRV record is verified before setup'
}

if (-not (Test-Path -LiteralPath $media)) {
    throw "SQL Server 2019 Express media not found: $media"
}

$service = Get-Service -Name 'MSSQLSERVER' -ErrorAction SilentlyContinue
if ($service -and $service.Status -eq 'Running') {
    throw 'Unexpected SQL Server default instance already exists before per-instance install'
}

if ($dc -notmatch '^\d{1,3}(\.\d{1,3}){3}$') {
    throw "DC_IP must be an IPv4 address before SQL setup; received '$dc'"
}
$upAdapters = @(Get-NetAdapter | Where-Object Status -eq 'Up')
if ($upAdapters.Count -eq 0) { throw 'No active network adapter is available before SQL setup' }
foreach ($nic in $upAdapters) {
    Set-DnsClientServerAddress -InterfaceIndex $nic.ifIndex -ServerAddresses $dc -ErrorAction Stop
}
ipconfig /flushdns | Out-Null
$dnsDeadline = (Get-Date).AddMinutes(3)
$srvRecords = @()
do {
    $srvRecords = @(Resolve-DnsName -Name "_ldap._tcp.dc._msdcs.$domain" -Type SRV -Server $dc -ErrorAction SilentlyContinue)
    if ($srvRecords.Count -gt 0) { break }
    Start-Sleep -Seconds 5
} while ((Get-Date) -lt $dnsDeadline)
if ($srvRecords.Count -eq 0) {
    $dnsState = @($upAdapters | ForEach-Object {
        $servers = (Get-DnsClientServerAddress -InterfaceIndex $_.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue).ServerAddresses -join ','
        "$($_.Name)=$servers"
    }) -join '; '
    $dnsReachable = Test-NetConnection -ComputerName $dc -Port 53 -InformationLevel Quiet -WarningAction SilentlyContinue
    throw "DC DNS did not return the $domain LDAP SRV record (DC_IP=$dc, tcp53=$dnsReachable, adapters=$dnsState)"
}
Write-Output "SQL setup DNS resolved $domain DC $($srvRecords[0].NameTarget) via $dc"

# SQL setup failed on the WinRM provisioner path while DPAPI protected its secure XML state (0x80070005).
# Run only the installer as the local SYSTEM service account; keep all challenge provisioning on WinRM.
$workerPath = 'C:\sysbox\run-sql-setup-system.ps1'
$exitPath = 'C:\sysbox\sql-setup-system.exit'
$errorPath = 'C:\sysbox\sql-setup-system.error'
$taskName = 'SysboxL4SqlExpressSetup'
Remove-Item -LiteralPath $exitPath, $errorPath -Force -ErrorAction SilentlyContinue
$workerScript = @'
$ErrorActionPreference = 'Stop'
$media = 'C:\ProgramData\Sysbox\L4\SQL2019Express\SQLEXPR_x64_ENU.exe'
$exitPath = 'C:\sysbox\sql-setup-system.exit'
$errorPath = 'C:\sysbox\sql-setup-system.error'
$setupArguments = @(
    '/Q',
    '/ACTION=Install',
    '/FEATURES=SQL',
    '/INSTANCENAME=MSSQLSERVER',
    '/SQLSVCACCOUNT="NT AUTHORITY\NETWORK SERVICE"',
    '/SQLSYSADMINACCOUNTS="BUILTIN\Administrators"',
    '/TCPENABLED=1',
    '/UPDATEENABLED=0',
    '/IACCEPTSQLSERVERLICENSETERMS',
    '/SUPPRESSPRIVACYSTATEMENTNOTICE',
    '/ERRORREPORTING=0',
    '/INDICATEPROGRESS'
)
try {
    $p = Start-Process -FilePath $media -ArgumentList $setupArguments -Wait -PassThru
    [System.IO.File]::WriteAllText($exitPath, [string]$p.ExitCode, [System.Text.Encoding]::ASCII)
} catch {
    [System.IO.File]::WriteAllText($errorPath, $_.Exception.ToString(), [System.Text.Encoding]::UTF8)
    [System.IO.File]::WriteAllText($exitPath, '1', [System.Text.Encoding]::ASCII)
}
'@
Set-Content -LiteralPath $workerPath -Value $workerScript -Encoding UTF8
$action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$workerPath`""
$principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
Register-ScheduledTask -TaskName $taskName -Action $action -Principal $principal -Force | Out-Null
Start-ScheduledTask -TaskName $taskName
$setupDeadline = (Get-Date).AddHours(2)
$nextProgress = (Get-Date).AddMinutes(1)
do {
    if (Test-Path -LiteralPath $exitPath) { break }
    Start-Sleep -Seconds 10
    if ((Get-Date) -ge $nextProgress) {
        Write-Output 'SQL Server setup task still running as SYSTEM'
        $nextProgress = (Get-Date).AddMinutes(1)
    }
} while ((Get-Date) -lt $setupDeadline)
if (-not (Test-Path -LiteralPath $exitPath)) {
    $taskInfo = Get-ScheduledTaskInfo -TaskName $taskName -ErrorAction SilentlyContinue
    $taskState = (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue).State
    throw "SQL Server setup task timed out (state=$taskState, last_result=$($taskInfo.LastTaskResult))"
}
$installProcess = [pscustomobject]@{ ExitCode = [int](Get-Content -LiteralPath $exitPath -Raw) }
if ($installProcess.ExitCode -in @(0, 3010)) {
    Unregister-ScheduledTask -TaskName $taskName -Confirm:$false | Out-Null
    Remove-Item -LiteralPath $workerPath, $exitPath, $errorPath -Force -ErrorAction SilentlyContinue
}
if ($installProcess.ExitCode -notin @(0, 3010)) {
    $logRoot = 'C:\Program Files\Microsoft SQL Server\150\Setup Bootstrap\Log'
    $summary = Get-ChildItem -LiteralPath $logRoot -Filter 'Summary.txt' -File -Recurse -ErrorAction SilentlyContinue |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    $detail = Get-ChildItem -LiteralPath $logRoot -Filter 'Detail.txt' -File -Recurse -ErrorAction SilentlyContinue |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    $summaryText = if ($summary) { (Get-Content -LiteralPath $summary.FullName -Tail 45) -join ' | ' } else { 'Summary.txt missing' }
    $detailText = if ($detail) {
        (Select-String -LiteralPath $detail.FullName -Pattern 'error|failed|exception|DNS|IPv4' -CaseSensitive:$false |
            Select-Object -Last 25 | ForEach-Object { $_.Line }) -join ' | '
    } else { 'Detail.txt missing' }
    $dnsState = @($upAdapters | ForEach-Object {
        $servers = (Get-DnsClientServerAddress -InterfaceIndex $_.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue).ServerAddresses -join ','
        "$($_.Name)=$servers"
    }) -join '; '
    throw "SQL Server Express setup failed (exit $($installProcess.ExitCode), DC_IP=$dc, adapters=$dnsState). Summary: $summaryText. Detail errors: $detailText"
}

$deadline = (Get-Date).AddMinutes(5)
do {
    $service = Get-Service -Name 'MSSQLSERVER' -ErrorAction SilentlyContinue
    if ($service -and $service.Status -eq 'Running') { break }
    if ($service -and $service.Status -ne 'Running') {
        Start-Service -Name 'MSSQLSERVER' -ErrorAction SilentlyContinue
    }
    Start-Sleep -Seconds 5
} while ((Get-Date) -lt $deadline)

$service = Get-Service -Name 'MSSQLSERVER' -ErrorAction SilentlyContinue
if (-not $service -or $service.Status -ne 'Running') {
    throw 'SQL Server default instance did not reach Running state within five minutes'
}

# Callers normally register an MSSQLSvc SPN and connect to TCP/1433. Express can
# otherwise choose a dynamic port, so pin the default instance to the static
# port below and permit it through Windows Firewall before continuing with the
# per-node provisioning.
$instanceNames = 'HKLM:\SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL'
$instanceId = (Get-ItemProperty -LiteralPath $instanceNames -ErrorAction Stop).MSSQLSERVER
if (-not $instanceId) {
    throw 'SQL Server default instance ID was not registered after setup'
}
$tcpPath = "HKLM:\SOFTWARE\Microsoft\Microsoft SQL Server\$instanceId\MSSQLServer\SuperSocketNetLib\Tcp"
$tcpAll = Join-Path $tcpPath 'IPAll'
if (-not (Test-Path -LiteralPath $tcpAll)) {
    throw "SQL Server TCP/IP registry settings were not found: $tcpAll"
}
Set-ItemProperty -LiteralPath $tcpPath -Name Enabled -Value 1
Set-ItemProperty -LiteralPath $tcpAll -Name TcpDynamicPorts -Value ''
Set-ItemProperty -LiteralPath $tcpAll -Name TcpPort -Value '1433'
Get-NetFirewallRule -DisplayName 'L4 SQL tcp 1433' -ErrorAction SilentlyContinue |
    Remove-NetFirewallRule -ErrorAction SilentlyContinue
New-NetFirewallRule -DisplayName 'L4 SQL tcp 1433' -Direction Inbound -Action Allow `
    -Protocol TCP -LocalPort 1433 | Out-Null
Restart-Service -Name 'MSSQLSERVER' -Force
$tcpDeadline = (Get-Date).AddMinutes(2)
do {
    $listener = Get-NetTCPConnection -State Listen -LocalPort 1433 -ErrorAction SilentlyContinue |
        Select-Object -First 1
    if ($listener) { break }
    Start-Sleep -Seconds 3
} while ((Get-Date) -lt $tcpDeadline)
if (-not $listener) {
    throw 'SQL Server did not open the required static TCP/1433 listener'
}

$sqlcmdCandidates = @(
    'C:\Program Files\Microsoft SQL Server\Client SDK\ODBC\170\Tools\Binn\SQLCMD.EXE',
    'C:\Program Files\Microsoft SQL Server\150\Tools\Binn\SQLCMD.EXE',
    'C:\Program Files\Microsoft SQL Server\160\Tools\Binn\SQLCMD.EXE'
)
$sqlcmd = $sqlcmdCandidates | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
if (-not $sqlcmd) {
    $sqlcmd = Get-Command 'sqlcmd.exe' -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source -First 1
}
if (-not $sqlcmd) {
    throw 'SQL Server setup completed but sqlcmd.exe is missing; L4 provisioning requires it'
}

$version = & $sqlcmd -S localhost -E -b -Q 'SELECT @@VERSION;'
if ($LASTEXITCODE -ne 0 -or -not $version) {
    throw "sqlcmd could not query the SQL Server default instance (exit $LASTEXITCODE)"
}

[ordered]@{
    engine_service = $service.Status.ToString()
    setup_exit_code = $installProcess.ExitCode
    sqlcmd_path = $sqlcmd
    version = ($version -join ' ').Trim()
    note = 'Installed in this VM writable overlay; do not Sysprep or cache the installed SQL Express instance.'
} | ConvertTo-Json -Compress
